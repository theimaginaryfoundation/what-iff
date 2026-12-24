package accountdeletion

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent/accountdeletion"
	"github.com/theimaginaryfoundation/what-iff/ent/agentjobrun"
	"github.com/theimaginaryfoundation/what-iff/ent/agentprompt"
	"github.com/theimaginaryfoundation/what-iff/ent/auditlog"
	"github.com/theimaginaryfoundation/what-iff/ent/browsersession"
	"github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmcptoolstate"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessagecontextitem"
	"github.com/theimaginaryfoundation/what-iff/ent/chatskillstate"
	"github.com/theimaginaryfoundation/what-iff/ent/checkpointsnapshot"
	"github.com/theimaginaryfoundation/what-iff/ent/compactionevent"
	"github.com/theimaginaryfoundation/what-iff/ent/embedding"
	"github.com/theimaginaryfoundation/what-iff/ent/fileattachment"
	"github.com/theimaginaryfoundation/what-iff/ent/filechunk"
	"github.com/theimaginaryfoundation/what-iff/ent/job"
	"github.com/theimaginaryfoundation/what-iff/ent/marker"
	"github.com/theimaginaryfoundation/what-iff/ent/memory"
	"github.com/theimaginaryfoundation/what-iff/ent/memorymergeevent"
	"github.com/theimaginaryfoundation/what-iff/ent/personalitypromptchange"
	"github.com/theimaginaryfoundation/what-iff/ent/role"
	"github.com/theimaginaryfoundation/what-iff/ent/shareban"
	"github.com/theimaginaryfoundation/what-iff/ent/shareunlockattempt"
	"github.com/theimaginaryfoundation/what-iff/ent/toolcall"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
)

// Step deletes one table's rows for an account, in batches. Its rows are those whose Key column
// holds the user id (Via nil) or the id of a row Via selects for the account. Steps exist for
// two reasons: tables with no foreign key to the account, which no cascade reaches, and large
// tables a single cascading DELETE of the user row would delete in one long transaction.
type Step struct {
	Table string
	// Key is the column that ties a row to the account (directly, or through Via).
	Key string
	// Via, when set, means Key holds the id of a row of Via.Table that belongs to the account.
	Via *Step
	// IDColumn is the table's primary key; empty means "id".
	IDColumn string
}

func (s Step) idColumn() string {
	if s.IDColumn == "" {
		return "id"
	}
	return s.IDColumn
}

// owned returns the predicate selecting the step's rows for userID.
func (s Step) owned(b *entsql.DialectBuilder, userID uuid.UUID) *entsql.Predicate {
	if s.Via == nil {
		return entsql.EQ(s.Key, userID)
	}
	parent := b.Select(s.Via.idColumn()).From(b.Table(s.Via.Table)).Where(s.Via.owned(b, userID))
	return entsql.In(s.Key, parent)
}

// batchDelete builds DELETE FROM t WHERE id IN (SELECT id FROM t WHERE <owned> LIMIT n). The
// database picks the batch, so the purge never reads the rows it deletes.
func (s Step) batchDelete(b *entsql.DialectBuilder, userID uuid.UUID, n int) (string, []any) {
	batch := b.Select(s.idColumn()).From(b.Table(s.Table)).Where(s.owned(b, userID)).Limit(n)
	return b.Delete(s.Table).Where(entsql.In(s.idColumn(), batch)).Query()
}

// Ownership roots the steps hang off.
var (
	chatsOf       = &Step{Table: chat.Table, Key: chat.OwnerColumn}
	messagesOf    = &Step{Table: chatmessage.Table, Key: chatmessage.ChatColumn, Via: chatsOf}
	memoriesOf    = &Step{Table: memory.Table, Key: memory.OwnerColumn}
	attachmentsOf = &Step{Table: fileattachment.Table, Key: fileattachment.OwnerColumn}
)

// publicSteps run in order: children before the parents they hang off, because a parent's step
// selects its children's rows through the parent table.
var publicSteps = []Step{
	// Leaves of the conversation tree, the largest tables.
	{Table: toolcall.Table, Key: toolcall.ChatMessageColumn, Via: messagesOf},
	{Table: chatmessagecontextitem.Table, Key: chatmessagecontextitem.ChatMessageColumn, Via: messagesOf},
	// No foreign key to chats: keyed by a plain chat_id.
	{Table: chatmcptoolstate.Table, Key: chatmcptoolstate.FieldChatID, Via: chatsOf},
	{Table: chatskillstate.Table, Key: chatskillstate.FieldChatID, Via: chatsOf},
	// Embeddings reference memories with NO ACTION, so they must go before memories do.
	{Table: embedding.Table, Key: embedding.MemoryColumn, Via: memoriesOf},
	{Table: filechunk.Table, Key: filechunk.FileAttachmentColumn, Via: attachmentsOf},
	// Append-only logs keyed by a plain user_id (no foreign key, so no cascade reaches them).
	{Table: memorymergeevent.Table, Key: memorymergeevent.FieldUserID},
	{Table: compactionevent.Table, Key: compactionevent.FieldUserID},
	{Table: checkpointsnapshot.Table, Key: checkpointsnapshot.FieldUserID},
	{Table: personalitypromptchange.Table, Key: personalitypromptchange.FieldUserID},
	{Table: agentprompt.Table, Key: agentprompt.FieldUserID},
	// Only the record of it: the browser itself closes within its idle timeout.
	{Table: browsersession.Table, Key: browsersession.FieldUserID},
	{Table: agentjobrun.Table, Key: agentjobrun.FieldUserID},
	{Table: auditlog.Table, Key: auditlog.FieldSubjectUserID},
	// The big parents, batched so the final cascade from the user row is small.
	*messagesOf,
	*memoriesOf,
	*attachmentsOf,
	*chatsOf,
	{Table: job.Table, Key: job.OwnerColumn},
}

// NotUserData lists the tables that hold no account's data, with why. Every table in the schema
// must be covered by a step, reached by a cascade from a covered table, or listed here;
// CheckInventory enforces it, so a new table cannot be added without deciding.
var NotUserData = map[string]string{
	user.Table: "the account row itself; deleted last, its cascades cover the rest",
	// Not content, but still about a person: the tombstone has its own retention to decide.
	accountdeletion.Table:    "the deletion request and tombstone: user id, timestamps, keyed email hash, billing refs; no content",
	role.Table:               "the deployment's role catalog",
	marker.Table:             "one-time boot steps of the deployment",
	shareunlockattempt.Table: "share-link passcode tries, by keyed visitor-address hash; pruned after a day",
	shareban.Table:           "share-link bans, by keyed visitor-address hash; pruned after they end",
}

// PurgeSteps returns every step the purge runs, in order: the public ones, then the build's own
// (privatePurgeSteps, a swap point a private build fills for its tables).
func PurgeSteps() []Step {
	return append(slices.Clone(publicSteps), privatePurgeSteps()...)
}

// notUserData merges the public and the build's own not-user-data tables.
func notUserData() map[string]string {
	out := map[string]string{}
	for k, v := range NotUserData {
		out[k] = v
	}
	for k, v := range privateNotUserData() {
		out[k] = v
	}
	return out
}

// CheckInventory checks that the purge covers every table in tables (ent/migrate.Tables). A table
// is covered when a step deletes it, when it is the account itself, or when it has an ON DELETE
// CASCADE foreign key to a covered table (so deleting the account's rows there deletes its rows
// here). A table nothing covers must be listed in NotUserData. It returns every problem found.
func CheckInventory(tables []*schema.Table) error {
	steps := PurgeSteps()
	byName := map[string]*schema.Table{}
	for _, t := range tables {
		byName[t.Name] = t
	}

	var problems []string
	stepped := map[string]bool{}
	for _, s := range steps {
		for cur := &s; cur != nil; cur = cur.Via {
			t, ok := byName[cur.Table]
			if !ok {
				problems = append(problems, fmt.Sprintf("purge step names table %q, which is not in the schema", cur.Table))
				break
			}
			for _, col := range []string{cur.Key, cur.idColumn()} {
				if !hasColumn(t, col) {
					problems = append(problems, fmt.Sprintf("purge step on %q names column %q, which the table does not have", cur.Table, col))
				}
			}
		}
		stepped[s.Table] = true
	}

	skip := notUserData()
	for name := range skip {
		if _, ok := byName[name]; !ok {
			problems = append(problems, fmt.Sprintf("NotUserData lists %q, which is not in the schema", name))
		}
	}

	covered := map[string]bool{user.Table: true}
	for name := range stepped {
		covered[name] = true
	}
	// Cascades: a table is covered once any of its ON DELETE CASCADE foreign keys points at a
	// covered table. Iterate to a fixed point, since cascades chain.
	for changed := true; changed; {
		changed = false
		for _, t := range tables {
			if covered[t.Name] {
				continue
			}
			for _, fk := range t.ForeignKeys {
				if fk.RefTable != nil && covered[fk.RefTable.Name] && fk.OnDelete == schema.Cascade {
					covered[t.Name] = true
					changed = true
					break
				}
			}
		}
	}

	for _, t := range tables {
		if covered[t.Name] || skip[t.Name] != "" {
			continue
		}
		problems = append(problems, fmt.Sprintf(
			"table %q is not covered by the account purge: add a Step for it (internal/accountdeletion inventory), "+
				"give it an ON DELETE CASCADE foreign key to an account-owned table, or list it in NotUserData with why",
			t.Name))
	}
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return fmt.Errorf("account purge inventory:\n  %s", strings.Join(problems, "\n  "))
}

func hasColumn(t *schema.Table, name string) bool {
	for _, c := range t.Columns {
		if c.Name == name {
			return true
		}
	}
	return false
}
