package accountdeletion

import (
	"testing"

	"entgo.io/ent/dialect/sql/schema"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent/migrate"
)

// TestPurgeCoversEverySchemaTable fails when a table is added to ent/schema without deciding how
// the account purge deletes it. Fix it in inventory.go (or, for an overlay table, in the
// overlay's inventory_ext.go): add a Step, give the table an ON DELETE CASCADE foreign key to an
// account-owned table, or list it in NotUserData with the reason.
func TestPurgeCoversEverySchemaTable(t *testing.T) {
	require.NoError(t, CheckInventory(migrate.Tables))
}

func TestCheckInventoryFlagsAnUncoveredTable(t *testing.T) {
	users := &schema.Table{Name: "users", Columns: []*schema.Column{{Name: "id"}}}
	owned := &schema.Table{Name: "notes", Columns: []*schema.Column{{Name: "id"}, {Name: "user_id"}}}
	err := CheckInventory([]*schema.Table{users, owned})
	require.Error(t, err)
	require.Contains(t, err.Error(), `table "notes" is not covered`)
}

func TestCheckInventoryFollowsCascades(t *testing.T) {
	users := &schema.Table{Name: "users", Columns: []*schema.Column{{Name: "id"}}}
	parent := &schema.Table{Name: "folders", Columns: []*schema.Column{{Name: "id"}}}
	parent.ForeignKeys = []*schema.ForeignKey{{RefTable: users, OnDelete: schema.Cascade}}
	child := &schema.Table{Name: "pages", Columns: []*schema.Column{{Name: "id"}}}
	child.ForeignKeys = []*schema.ForeignKey{{RefTable: parent, OnDelete: schema.Cascade}}
	// A SET NULL key leaves the row behind, so it does not count.
	orphaned := &schema.Table{Name: "drafts", Columns: []*schema.Column{{Name: "id"}}}
	orphaned.ForeignKeys = []*schema.ForeignKey{{RefTable: users, OnDelete: schema.SetNull}}

	err := CheckInventory([]*schema.Table{users, parent, child, orphaned})
	require.Error(t, err)
	require.Contains(t, err.Error(), `"drafts"`)
	require.NotContains(t, err.Error(), `"pages"`)
	require.NotContains(t, err.Error(), `"folders"`)
}
