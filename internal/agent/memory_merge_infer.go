package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/memoryutil"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// memoryMergeGroupingPrompt is the TASK instruction for the merge/link pass. It is sent
// as a developer message on top of the agent's own persona system prompt (see
// inferMemoryMergeGroupsOnModel) so the same point of view that formed these memories decides
// how they fold — memory judgments made from a foreign POV misfire.
//
// Design priors baked in here (from the dedup design work):
//   - Weaken the similarity bar: match on FUNCTIONAL equivalence, not textual closeness. The
//     old prompt said "wording differs slightly", which under-merged obvious duplicates. Very
//     high textual similarity is not required to merge.
//   - AGGRESSIVENESS DIAL (currently medium, per tuning — the manual similarity tool liked a loose
//     ~0.4-0.6 cosine cutoff): the "bias STRONGLY toward merging" / "MERGE AGGRESSIVELY" language
//     below is the knob. Soften it if we see too much matching; the link carve-out below is what
//     stops aggression from eating related-but-distinct surfaces.
//   - merge vs link: true duplicates fold (merge); same-topic-different-function memories are
//     related-but-distinct and must be preserved as separate surfaces (link). Collapsing the
//     latter loses functional surface area.
//   - Repetition is corroboration: independent re-arrival at the same fact should RAISE
//     confidence, not lower it. Only downgrade when members actually disagree. The candidates
//     show their confidence so an answer below the highest is a judgment, not a guess; code
//     applies the rule either way (resolveGroupConfidence).
const memoryMergeGroupingPrompt = `You are reviewing your own long-term memory for consistency, in your own voice and point of view. You wrote (or would have written) these; decide which are really the same thing.

You receive a numbered list of memory candidates. Each has a scope tag (User = global, Chat = thread-specific) and may include its confidence and an existing memory_id.

## Your task

Group candidates that are functionally equivalent — same underlying fact, preference, rule, or constraint — even when phrased differently or at different specificity. Bias toward merging; over-merges are cheap to undo, scattered redundancy is not.

For each cluster, choose ONE relation:

**merge** — Members assert the SAME fact. Fold into one canonical statement that preserves every load-bearing detail (IDs, channel names, exact rules, numbers). If unsure whether two are "same enough," prefer merge. Match on what the memory DOES, not what it's ABOUT — two memories about the same topic but serving different functions are link, not merge.

**link** — Members share a topic or event but serve DIFFERENT functions (technical lesson vs. emotional meaning vs. narrative vs. open question vs. metaphor). Each preserves a surface the others do not. Keep separate; cross-reference with a short shared label. This is the one case where similar-looking memories must NOT collapse.

## Rules

- Every candidate appears in exactly one group. Singletons use relation "merge".
- NEVER group across scopes. User and Chat are always separate groups.
- Do not group genuinely unrelated facts.
- Confidence: independent re-arrival at the same fact = corroboration → keep HIGHEST confidence. Only downgrade when members contradict each other; a member's own low confidence is not by itself a reason to lower the group.
- Keep output compact: for any SINGLE-member group (a memory kept as-is), leave canonical_content EMPTY ("") — never echo the memory's text back. Only fill canonical_content when merging two or more members (the folded statement) or labeling a link.

Return JSON groups with member_indices, relation, canonical_content, scope, and confidence.`

var memoryMergeGroupingSchema = provider.GenerateSchema[models.MemoryMergeGroupingResponse]()

// memoryMergeMaxOutputTokens gives the grouping pass headroom well beyond DefaultMaxContentLength
// (8192). With ~100 candidates the JSON groups array can exceed 8k and truncate mid-array, which
// broke strict JSON parsing and failed the whole merge. Paired with empty canonical_content for
// singletons (see the prompt) and truncation salvage, this keeps the pass working at scale.
const memoryMergeMaxOutputTokens = 16384

type memoryMergeCandidate struct {
	Content string
	Scope   string
	// Confidence is empty when unknown: a stored memory reached only through the MemoryRefs
	// snapshot, which carries none, until refreshStoredCandidates reads it.
	Confidence models.MemoryConfidence
	MemoryID   *uuid.UUID
	IsNew      bool
	// Starred is known only for stored memories loaded this turn (liveMemories). A starred member
	// is its group's survivor and is never absorbed; the planner also skips embedding a canonical
	// rewrite the datastore would decline anyway.
	Starred bool
	// Origin is set for new candidates only: the provenance the checkpoint writes with and the
	// speaker extraction named. Stored memories keep their own origin in the database.
	Origin models.MemoryOrigin
	// About is set for new candidates only: the subjects extraction named for the fact.
	About []string
}

func dedupeContextMemoryRefs(refs []provider.ContextMemoryRef) []models.ContextMemoryRef {
	if len(refs) == 0 {
		return nil
	}
	out := make([]models.ContextMemoryRef, 0, len(refs))
	seen := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		content := strings.TrimSpace(ref.Content)
		if content == "" {
			continue
		}
		scope := normalizeMemoryScope(ref.Scope)
		if scope == "" {
			continue
		}
		item := models.ContextMemoryRef{Content: content, Scope: scope}
		// Dedup by id when the ref carries one, so distinct duplicate rows (same content, different
		// ids) both survive to become merge candidates. Only id-less refs fall back to content+scope.
		var key string
		if idStr := strings.TrimSpace(ref.MemoryID); idStr != "" {
			if parsed, err := uuid.Parse(idStr); err == nil {
				item.MemoryID = &parsed
				key = "id\x00" + parsed.String()
			}
		}
		if key == "" {
			key = "cs\x00" + memoryutil.NormalizeContentForDedupe(memoryutil.StripMemoryContextMetadata(content)) + "\x00" + scope
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, item)
	}
	return out
}

func buildMemoryMergeCandidates(modelContext *provider.ModelContext, liveMemories []*models.Memory, extracted []memoryutil.CollapsedExtractedMemory) []memoryMergeCandidate {
	contextRefs := dedupeContextMemoryRefs(nil)
	if modelContext != nil {
		contextRefs = dedupeContextMemoryRefs(modelContext.MemoryRefs)
	}
	candidates := make([]memoryMergeCandidate, 0, len(contextRefs)+len(liveMemories)+len(extracted))

	// Dedup so the SAME memory reachable through more than one path appears once, WITHOUT
	// collapsing genuinely distinct duplicate rows. modelContext.MemoryRefs is a snapshot frozen
	// before the turn's tool calls; memories pulled in later by find_context() land only in
	// chatCtx.liveMemories. We fold both in below.
	//
	// An id-bearing candidate is deduped ONLY against its own id: two distinct rows that share
	// normalized content are exactly the duplicate cluster the merger must SEE and fold, so they
	// must NOT collapse here. (In practice exact-content dupes are usually removed upstream when
	// memories are added to context; this keeps the merger correct if any slip through — near-dupes
	// with distinct wording already survive, since their content differs.) Content+scope dedup is
	// kept only for id-less candidates so an id-less echo of an already-added memory doesn't spawn a
	// spurious new merged row.
	seenID := make(map[string]struct{})
	seenContentScope := make(map[string]struct{})
	// markSeen always records a candidate's id (when present) and its content+scope, so a later
	// reference to the same row (or a later id-less echo of it) can be recognised.
	markSeen := func(id *uuid.UUID, content, scope string) {
		if id != nil && *id != uuid.Nil {
			seenID[id.String()] = struct{}{}
		}
		seenContentScope[memoryutil.NormalizeContentForDedupe(content)+"\x00"+scope] = struct{}{}
	}
	// alreadySeen reports whether a candidate is a REPEAT of one already added — the only thing we
	// skip. An id-bearing candidate is a repeat only when its exact id was already recorded (the same
	// row surfaced through two load paths); a not-yet-recorded id — including a distinct duplicate
	// row that shares content — is NOT a repeat and survives, so the merger can fold the cluster.
	// Only id-less candidates fall back to content+scope, so an id-less echo of an already-added
	// memory doesn't spawn a spurious new merged row.
	alreadySeen := func(id *uuid.UUID, content, scope string) bool {
		if id != nil && *id != uuid.Nil {
			_, isRepeatOfSameRow := seenID[id.String()]
			return isRepeatOfSameRow
		}
		_, isContentEcho := seenContentScope[memoryutil.NormalizeContentForDedupe(content)+"\x00"+scope]
		return isContentEcho
	}

	for _, ref := range contextRefs {
		content := memoryutil.StripMemoryContextMetadata(ref.Content)
		if strings.TrimSpace(content) == "" || ref.Scope == "" {
			continue
		}
		candidates = append(candidates, memoryMergeCandidate{
			Content:  content,
			Scope:    ref.Scope,
			MemoryID: ref.MemoryID,
		})
		markSeen(ref.MemoryID, content, ref.Scope)
	}

	// find_context() results (and any other tool-loaded memories) accumulate in
	// chatCtx.liveMemories but are NOT in the frozen MemoryRefs snapshot. Functionally they are
	// identical to the prefetched context memories, so include them as candidates too — deduped by
	// id / content+scope against what we already added.
	for _, mem := range liveMemories {
		if mem == nil {
			continue
		}
		scope := normalizeMemoryScope(mem.Scope)
		content := strings.TrimSpace(mem.Content)
		if content == "" || scope == "" {
			continue
		}
		var idPtr *uuid.UUID
		if mem.ID != uuid.Nil {
			id := mem.ID
			idPtr = &id
		}
		if alreadySeen(idPtr, content, scope) {
			continue
		}
		candidates = append(candidates, memoryMergeCandidate{
			Content: content,
			Scope:   scope,
			// The pipeline reasons in buckets; the stored float is bucketed back for the candidate.
			Confidence: models.MemoryConfidenceFromFloat(mem.Confidence),
			MemoryID:   idPtr,
		})
		markSeen(idPtr, content, scope)
	}

	applyLiveMemoryTraits(candidates, liveMemories)

	for _, item := range extracted {
		scope := normalizeMemoryScope(item.Scope)
		if scope == "" {
			continue
		}
		candidates = append(candidates, memoryMergeCandidate{
			Content:    item.Content,
			Scope:      scope,
			Confidence: item.Confidence,
			IsNew:      true,
			Origin:     item.Origin(),
			About:      item.About,
		})
		for dup := 1; dup < item.BatchDuplicateCount; dup++ {
			candidates = append(candidates, memoryMergeCandidate{
				Content:    item.Content,
				Scope:      scope,
				Confidence: item.Confidence,
				IsNew:      true,
				Origin:     item.Origin(),
			})
		}
	}
	return candidates
}

func formatMemoryMergeCandidateList(candidates []memoryMergeCandidate) string {
	var b strings.Builder
	for i, c := range candidates {
		line := fmt.Sprintf("%d. %s", i, c.Content)
		if c.MemoryID != nil {
			line += fmt.Sprintf(" [memory_id=%s]", c.MemoryID.String())
		}
		if c.IsNew {
			line += " [new]"
		}
		if c.Scope != "" {
			line += fmt.Sprintf(" [scope=%s]", c.Scope)
		}
		if c.Confidence != "" {
			line += fmt.Sprintf(" [confidence=%s]", c.Confidence)
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String())
}

func (a *Agent) inferMemoryMergeGroupsOnModel(ctx context.Context, userID uuid.UUID, personaInstructions string, candidates []memoryMergeCandidate) ([]models.MemoryMergeGroupProposal, error) {
	// POV consistency: the agent's own persona system prompt is the top-level instruction, so
	// the same self that formed these memories judges how they fold. The merge task rides as a
	// developer message. When no persona is available we fall back to the task prompt alone.
	instructions := strings.TrimSpace(personaInstructions)
	var history []provider.UtilityMessage
	if instructions == "" {
		instructions = memoryMergeGroupingPrompt
	} else {
		history = []provider.UtilityMessage{{Role: provider.UtilityMessageDeveloper, Text: memoryMergeGroupingPrompt}}
	}
	text, err := a.CallUtility(ctx, provider.UtilityRequest{
		Role:            provider.UtilityRoleMemoryMerge,
		CallPath:        telemetry.CallPathMemory,
		Instructions:    instructions,
		History:         history,
		Input:           formatMemoryMergeCandidateList(candidates),
		MaxOutputTokens: memoryMergeMaxOutputTokens,
		SafetyUserID:    userID.String(),
		Schema: &provider.UtilitySchema{
			Name:        "MemoryMergeGrouping",
			Description: "Memory merge grouping JSON",
			Schema:      memoryMergeGroupingSchema,
		},
	})
	if err != nil {
		return nil, err
	}
	var parsed models.MemoryMergeGroupingResponse
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		// Strict JSON output does not survive truncation at MaxOutputTokens (a cut-off response is
		// still invalid JSON). Salvage every complete group object rather than losing the whole
		// pass; the fail-forward design tolerates the dropped tail (any candidate left uncovered is
		// exact-grouped by the caller, and re-merged on a later checkpoint).
		salvaged := salvageMemoryMergeGroups(text)
		if len(salvaged) == 0 {
			return nil, fmt.Errorf("parse memory merge grouping (output_len=%d): %w", len(text), err)
		}
		a.logger.Warn("memory merge grouping output was truncated; salvaged complete groups",
			zap.Int("salvaged_groups", len(salvaged)),
			zap.Int("output_len", len(text)))
		return salvaged, nil
	}
	return parsed.Groups, nil
}

// salvageMemoryMergeGroups recovers as many complete group objects as possible from a (possibly
// truncated) grouping response. The response is a single object {"groups":[ {...}, {...}, ... ]};
// we stream-decode array elements and stop at the first one that fails to parse (the truncated
// tail). Returns nil when nothing usable is present.
func salvageMemoryMergeGroups(raw string) []models.MemoryMergeGroupProposal {
	start := strings.IndexByte(raw, '[')
	if start < 0 {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(raw[start:]))
	if _, err := dec.Token(); err != nil { // consume the opening '['
		return nil
	}
	var groups []models.MemoryMergeGroupProposal
	for dec.More() {
		var g models.MemoryMergeGroupProposal
		if err := dec.Decode(&g); err != nil {
			break // truncated / malformed element — keep everything before it
		}
		groups = append(groups, g)
	}
	return groups
}

func (a *Agent) inferMemoryMergeGroups(ctx context.Context, userID uuid.UUID, personaInstructions string, candidates []memoryMergeCandidate) []models.MemoryMergeGroupProposal {
	if len(candidates) <= 1 {
		return fallbackExactMergeGroups(candidates)
	}
	groups, err := a.inferMemoryMergeGroupsOnModel(ctx, userID, personaInstructions, candidates)
	if err != nil {
		a.logger.Warn("memory merge grouping inference failed; falling back to exact match", zap.Error(err))
		return fallbackExactMergeGroups(candidates)
	}
	if len(groups) == 0 {
		return fallbackExactMergeGroups(candidates)
	}
	groups = normalizeMergeGroups(filterGroupsByScopeConsistency(groups, candidates))
	// Singletons now arrive with empty canonical_content (prompt trims them to shrink output); fill
	// it from the member before planning, since persistence requires non-empty canonical content.
	backfillCanonicalContent(groups, candidates)
	resolveGroupConfidence(groups, candidates)
	// Completeness net: any candidate the model omitted or a truncation dropped is exact-grouped so
	// it is still processed. Fail-forward — this may create a duplicate that a later checkpoint
	// merges back, which is acceptable.
	return ensureAllCandidatesCovered(groups, candidates)
}

func fallbackExactMergeGroups(candidates []memoryMergeCandidate) []models.MemoryMergeGroupProposal {
	if len(candidates) == 0 {
		return nil
	}
	all := make([]int, len(candidates))
	for i := range candidates {
		all[i] = i
	}
	return exactMergeGroupsForIndices(candidates, all)
}

// exactMergeGroupsForIndices groups the given candidate indices into merge proposals keyed by
// normalized content + scope (an exact-duplicate fold with no LLM). Used as the offline fallback and
// to cover candidates the grouping inference left out.
func exactMergeGroupsForIndices(candidates []memoryMergeCandidate, indices []int) []models.MemoryMergeGroupProposal {
	if len(indices) == 0 {
		return nil
	}
	type bucket struct {
		indices []int
		scope   string
	}
	buckets := make(map[string]*bucket)
	order := make([]string, 0)
	for _, i := range indices {
		if i < 0 || i >= len(candidates) {
			continue
		}
		c := candidates[i]
		key := memoryutil.NormalizeContentForDedupe(c.Content) + "\x00" + c.Scope
		b, ok := buckets[key]
		if !ok {
			b = &bucket{scope: c.Scope}
			buckets[key] = b
			order = append(order, key)
		}
		b.indices = append(b.indices, i)
	}
	groups := make([]models.MemoryMergeGroupProposal, 0, len(order))
	for _, key := range order {
		b := buckets[key]
		groups = append(groups, models.MemoryMergeGroupProposal{
			MemberIndices:    append([]int(nil), b.indices...),
			Relation:         models.MemoryMergeRelationMerge,
			CanonicalContent: candidates[b.indices[0]].Content,
			Scope:            b.scope,
			Confidence:       highestMemberConfidence(b.indices, candidates),
		})
	}
	return groups
}

// backfillCanonicalContent fills empty canonical_content (which singletons now emit, to keep the
// grouping output small) from the group's first valid member, so downstream persistence — which
// drops empty-content groups — has real content to write.
func backfillCanonicalContent(groups []models.MemoryMergeGroupProposal, candidates []memoryMergeCandidate) {
	for i := range groups {
		if strings.TrimSpace(groups[i].CanonicalContent) != "" {
			continue
		}
		for _, idx := range groups[i].MemberIndices {
			if idx >= 0 && idx < len(candidates) && strings.TrimSpace(candidates[idx].Content) != "" {
				groups[i].CanonicalContent = candidates[idx].Content
				break
			}
		}
	}
}

// highestMemberConfidence is the highest known confidence among a group's members, or empty when
// none is known.
func highestMemberConfidence(indices []int, candidates []memoryMergeCandidate) models.MemoryConfidence {
	var highest models.MemoryConfidence
	for _, idx := range indices {
		if idx < 0 || idx >= len(candidates) || candidates[idx].Confidence == "" {
			continue
		}
		if c := candidates[idx].Confidence; highest == "" || c.Float() > highest.Float() {
			highest = c
		}
	}
	return highest
}

// resolveGroupConfidence sets each merge group's confidence from its members. Repetition is
// corroboration, so it is their highest, whatever the model answered above that. An answer below
// the highest for two or more members is the downgrade the prompt allows when they disagree, and
// stands, marked ConfidenceLowered. A memory on its own keeps its confidence.
func resolveGroupConfidence(groups []models.MemoryMergeGroupProposal, candidates []memoryMergeCandidate) {
	for i := range groups {
		g := &groups[i]
		if g.Relation == models.MemoryMergeRelationLink {
			continue // linked members each keep their own
		}
		answer, highest := normalizeMergeConfidence(g.Confidence), highestMemberConfidence(g.MemberIndices, candidates)
		if len(g.MemberIndices) > 1 && answer != "" && highest != "" && answer.Float() < highest.Float() {
			g.Confidence, g.ConfidenceLowered = answer, true
			continue
		}
		g.Confidence = highest
	}
}

// normalizeMergeConfidence reads the model's confidence answer as one of the three buckets, or
// empty when it is none of them. Not every provider enforces the schema's enum, and an unknown
// string would otherwise read as medium (MemoryConfidence.Float) and so as a downgrade of a high
// group.
func normalizeMergeConfidence(c models.MemoryConfidence) models.MemoryConfidence {
	switch n := models.MemoryConfidence(strings.ToLower(strings.TrimSpace(string(c)))); n {
	case models.MemoryConfidenceLow, models.MemoryConfidenceMedium, models.MemoryConfidenceHigh:
		return n
	default:
		return ""
	}
}

// foldGroupConfidence settles the confidence a fold passes on once withoutOtherStarred has dropped
// the starred members it leaves alone: none of them may raise it, or make the model's answer read
// as a downgrade. It resolves the group again over the remaining members (a downgrade's Confidence
// is still the model's answer; otherwise it is the old highest, which is at least the new one).
// With a survivor the datastore reads the stored members' values from their locked rows, which
// also leaves out a member starred after planning, so only the new members' highest is passed on,
// empty when there are none. A downgrade passes as it is.
func foldGroupConfidence(group models.MemoryMergeGroupProposal, candidates []memoryMergeCandidate, hasSurvivor bool) models.MemoryMergeGroupProposal {
	groups := []models.MemoryMergeGroupProposal{group}
	groups[0].ConfidenceLowered = false
	resolveGroupConfidence(groups, candidates)
	group = groups[0]
	if hasSurvivor && !group.ConfidenceLowered && group.Relation != models.MemoryMergeRelationLink {
		var newMembers []int
		for _, idx := range group.MemberIndices {
			if idx >= 0 && idx < len(candidates) && candidates[idx].IsNew {
				newMembers = append(newMembers, idx)
			}
		}
		group.Confidence = highestMemberConfidence(newMembers, candidates)
	}
	return group
}

// ensureAllCandidatesCovered appends exact-merge groups for any candidate not already referenced by
// a group, so a partial/truncated inference never silently drops a candidate (notably a freshly
// extracted memory that must still be created).
func ensureAllCandidatesCovered(groups []models.MemoryMergeGroupProposal, candidates []memoryMergeCandidate) []models.MemoryMergeGroupProposal {
	covered := make(map[int]struct{})
	for _, g := range groups {
		for _, idx := range g.MemberIndices {
			if idx >= 0 && idx < len(candidates) {
				covered[idx] = struct{}{}
			}
		}
	}
	var uncovered []int
	for i := range candidates {
		if _, ok := covered[i]; !ok {
			uncovered = append(uncovered, i)
		}
	}
	if len(uncovered) == 0 {
		return groups
	}
	return append(groups, exactMergeGroupsForIndices(candidates, uncovered)...)
}

func filterGroupsByScopeConsistency(groups []models.MemoryMergeGroupProposal, candidates []memoryMergeCandidate) []models.MemoryMergeGroupProposal {
	out := make([]models.MemoryMergeGroupProposal, 0, len(groups))
	for _, group := range groups {
		groupScope := normalizeMemoryScope(group.Scope)
		if groupScope == "" {
			continue
		}
		valid := true
		for _, idx := range group.MemberIndices {
			if idx < 0 || idx >= len(candidates) {
				valid = false
				break
			}
			if candidates[idx].Scope != groupScope {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}
		group.Scope = groupScope
		out = append(out, group)
	}
	return out
}

// normalizeMergeGroups makes the model's grouping keep the rules the prompt sets and its output can
// still break: a candidate is in one group, once, and a group has members.
//   - A repeated index counts once.
//   - A group sharing a member with an earlier one is dropped, along with its text, which speaks for
//     that member too. ensureAllCandidatesCovered picks up the members nobody else has.
//   - A link of one is a merge of one: there is nothing to relate it to, but it must still be stored.
//     It then takes its member's own text, as a link's text is only a label.
func normalizeMergeGroups(groups []models.MemoryMergeGroupProposal) []models.MemoryMergeGroupProposal {
	out := make([]models.MemoryMergeGroupProposal, 0, len(groups))
	claimed := make(map[int]struct{})
	for _, group := range groups {
		members := make([]int, 0, len(group.MemberIndices))
		overlaps := false
		for _, idx := range group.MemberIndices {
			if _, taken := claimed[idx]; taken {
				overlaps = true
				break
			}
			if !slices.Contains(members, idx) {
				members = append(members, idx)
			}
		}
		if overlaps || len(members) == 0 {
			continue
		}
		for _, idx := range members {
			claimed[idx] = struct{}{}
		}
		if len(members) == 1 && (len(group.MemberIndices) > 1 || group.Relation == models.MemoryMergeRelationLink) {
			group.Relation = models.MemoryMergeRelationMerge
			group.CanonicalContent = ""
		}
		group.MemberIndices = members
		out = append(out, group)
	}
	return out
}

// groupHasNewMember reports whether any member of the group is a freshly-extracted candidate
// (as opposed to a memory already loaded from storage). Used only as a no-op guard now that the
// merge trigger no longer *requires* a new member — see compactMemoriesFromCheckpoint.
func groupHasNewMember(group models.MemoryMergeGroupProposal, candidates []memoryMergeCandidate) bool {
	for _, idx := range group.MemberIndices {
		if idx < 0 || idx >= len(candidates) {
			continue
		}
		if candidates[idx].IsNew {
			return true
		}
	}
	return false
}

// applyLiveMemoryTraits copies the starred flag and confidence of loaded memories onto their
// candidates. Done as a pass after building because a memory first reached through the MemoryRefs
// snapshot (which carries neither) is deduped against its liveMemories copy.
func applyLiveMemoryTraits(candidates []memoryMergeCandidate, liveMemories []*models.Memory) {
	live := make(map[uuid.UUID]*models.Memory, len(liveMemories))
	for _, mem := range liveMemories {
		if mem != nil && mem.ID != uuid.Nil {
			live[mem.ID] = mem
		}
	}
	for i := range candidates {
		if id := candidates[i].MemoryID; id != nil {
			if mem, ok := live[*id]; ok {
				candidates[i].Starred = mem.Starred
				candidates[i].Confidence = models.MemoryConfidenceFromFloat(mem.Confidence)
			}
		}
	}
}

// survivorMemoryIDForGroup picks the stored member a merge group folds into and the ones it
// absorbs. The survivor is the first starred member, else the first stored one. No other starred
// member is absorbed: a star is the user's "keep this", so it stays active on its own.
func survivorMemoryIDForGroup(group models.MemoryMergeGroupProposal, candidates []memoryMergeCandidate) (*uuid.UUID, []uuid.UUID) {
	var stored []memoryMergeCandidate
	survivor := -1
	groupScope := normalizeMemoryScope(group.Scope)
	for _, idx := range group.MemberIndices {
		if idx < 0 || idx >= len(candidates) {
			continue
		}
		candidate := candidates[idx]
		if candidate.Scope != groupScope {
			continue
		}
		if candidate.MemoryID == nil {
			continue
		}
		if survivor < 0 || (candidate.Starred && !stored[survivor].Starred) {
			survivor = len(stored)
		}
		stored = append(stored, candidate)
	}
	if survivor < 0 {
		return nil, nil
	}
	survivorID := stored[survivor].MemoryID
	absorb := make([]uuid.UUID, 0, len(stored)-1)
	for _, c := range stored {
		if *c.MemoryID != *survivorID && !c.Starred {
			absorb = append(absorb, *c.MemoryID)
		}
	}
	return survivorID, absorb
}

// withoutOtherStarred drops the starred members a fold leaves alone (every one but the survivor),
// so the duplicate count and the merge history list only what was folded.
func withoutOtherStarred(group models.MemoryMergeGroupProposal, candidates []memoryMergeCandidate, survivorID *uuid.UUID) models.MemoryMergeGroupProposal {
	if survivorID == nil {
		return group
	}
	// A new slice: plans never change a shared proposal in place.
	members := make([]int, 0, len(group.MemberIndices))
	for _, idx := range group.MemberIndices {
		if idx >= 0 && idx < len(candidates) {
			if c := candidates[idx]; c.Starred && c.MemoryID != nil && *c.MemoryID != *survivorID {
				continue
			}
		}
		members = append(members, idx)
	}
	group.MemberIndices = members
	return group
}

func sourceMembersForGroup(group models.MemoryMergeGroupProposal, candidates []memoryMergeCandidate) []models.MemoryMergeSourceMember {
	if len(group.MemberIndices) == 0 {
		return nil
	}
	members := make([]models.MemoryMergeSourceMember, 0, len(group.MemberIndices))
	for _, idx := range group.MemberIndices {
		if idx < 0 || idx >= len(candidates) {
			continue
		}
		candidate := candidates[idx]
		members = append(members, models.MemoryMergeSourceMember{
			Content:    candidate.Content,
			Scope:      candidate.Scope,
			Confidence: candidate.Confidence,
			MemoryID:   candidate.MemoryID,
			IsNew:      candidate.IsNew,
		})
	}
	return members
}

// memoryCompactionPlan is the pure outcome of classifying inferred groups against candidates.
// Embeddings and datastore writes are applied separately (see applyMemoryCompactionPlan).
//
// Invariants assumed of inputs (normally guaranteed by inferMemoryMergeGroups /
// filterGroupsByScopeConsistency):
//   - group.Scope is already normalized (User|Chat) when non-empty
//   - MemberIndices reference in-range candidate slots when valid; out-of-range / cross-scope
//     indices are skipped rather than panicked
//   - SourceMembers on each plan mirrors sourceMembersForGroup over the group's MemberIndices
//
// Plan structs treat Group as immutable after planning — do not mutate shared proposals in place.
type memoryCompactionPlan struct {
	Folds []memoryFoldPlan
	Links []memoryLinkPlan
}

// memoryFoldPlan is one consolidate/create action ready for PersistMemoryMergeGroup.
//
// NeedsEmbedding means Group.CanonicalContent must be embedded before persisting: either there is
// no survivor (a new row is created), or the canonical phrasing differs from the content of a
// survivor not known to be starred, so the fold may rewrite and re-embed it. The datastore makes the
// final rewrite call (decideSurvivorRewrite), so a starred flag the planner could not see is still
// honoured there.
type memoryFoldPlan struct {
	Group            models.MemoryMergeGroupProposal
	SurvivorID       *uuid.UUID
	AbsorbIDs        []uuid.UUID
	DuplicatesFolded int
	NeedsEmbedding   bool
	SourceMembers    []models.MemoryMergeSourceMember
	// NewOrigin is the new members' combined origin (models.MergeOrigins); nil when the group has
	// none.
	NewOrigin *models.MemoryOrigin
	// NewAbout is the subjects the new members named, for the entity pages (memory_pages.go).
	NewAbout []string
	// NewAboutFacts is how many new members named any, which sets how many pages the fold may touch.
	NewAboutFacts int
	// NewMembersAlone stores the group's new members by themselves, in their own words. It is what to
	// do when the survivor turns out to be gone; empty when there is no survivor or no new member.
	NewMembersAlone []memoryFoldPlan
}

// memoryLinkNewMemberPlan is a freshly-extracted surface in a link cluster (embedding deferred).
type memoryLinkNewMemberPlan struct {
	Content    string
	Confidence models.MemoryConfidence
	Origin     models.MemoryOrigin
	About      []string
}

// memoryLinkPlan is one cross-reference action ready for PersistMemoryLinkGroup.
type memoryLinkPlan struct {
	Group         models.MemoryMergeGroupProposal
	Scope         string
	ExistingIDs   []uuid.UUID
	NewMembers    []memoryLinkNewMemberPlan
	SourceMembers []models.MemoryMergeSourceMember
}

// planMemoryCompaction partitions inferred groups into fold vs link actions and applies
// no-op / eligibility guards. Pure: no I/O, no embedding, no datastore mutation.
func planMemoryCompaction(groups []models.MemoryMergeGroupProposal, candidates []memoryMergeCandidate) memoryCompactionPlan {
	plan := memoryCompactionPlan{}
	for _, group := range groups {
		if group.Relation == models.MemoryMergeRelationLink {
			if link, ok := planLinkGroup(group, candidates); ok {
				plan.Links = append(plan.Links, link)
			}
			continue
		}
		if fold, ok := planFoldGroup(group, candidates); ok {
			plan.Folds = append(plan.Folds, fold)
		}
	}
	return plan
}

func planFoldGroup(group models.MemoryMergeGroupProposal, candidates []memoryMergeCandidate) (memoryFoldPlan, bool) {
	survivorID, absorbIDs := survivorMemoryIDForGroup(group, candidates)
	group = withoutOtherStarred(group, candidates, survivorID)
	group = foldGroupConfidence(group, candidates, survivorID != nil)
	hasNew := groupHasNewMember(group, candidates)

	// No-op guard: a single already-stored memory with nothing to fold would otherwise
	// spuriously inflate its own duplicate_count. Require the group to actually consolidate.
	if survivorID != nil && len(absorbIDs) == 0 && !hasNew {
		return memoryFoldPlan{}, false
	}

	duplicatesFolded := len(group.MemberIndices)
	if duplicatesFolded < 1 {
		duplicatesFolded = 1
	}

	var newAlone []memoryFoldPlan
	if survivorID != nil && hasNew {
		newAlone = planNewMembersAlone(group, candidates)
	}
	about, aboutFacts := newMemberSubjects(group, candidates)
	return memoryFoldPlan{
		Group:            group,
		SurvivorID:       survivorID,
		AbsorbIDs:        absorbIDs,
		DuplicatesFolded: duplicatesFolded,
		NeedsEmbedding:   survivorID == nil || survivorMayBeRewritten(group, candidates, *survivorID),
		SourceMembers:    sourceMembersForGroup(group, candidates),
		NewOrigin:        newMemberOrigin(group, candidates),
		NewAbout:         about,
		NewAboutFacts:    aboutFacts,
		NewMembersAlone:  newAlone,
	}, true
}

// planNewMembersAlone plans the folds that store a group's new members without its stored ones.
func planNewMembersAlone(group models.MemoryMergeGroupProposal, candidates []memoryMergeCandidate) []memoryFoldPlan {
	var newMembers []int
	for _, idx := range group.MemberIndices {
		if idx >= 0 && idx < len(candidates) && candidates[idx].IsNew {
			newMembers = append(newMembers, idx)
		}
	}
	return planMemoryCompaction(exactMergeGroupsForIndices(candidates, newMembers), candidates).Folds
}

// newMemberSubjects is every subject a group's new members named, in order, and how many members
// named any. Repeats are left in: memorysave de-duplicates by page and applies the cap of three per
// member.
func newMemberSubjects(group models.MemoryMergeGroupProposal, candidates []memoryMergeCandidate) (about []string, facts int) {
	for _, idx := range group.MemberIndices {
		if idx >= 0 && idx < len(candidates) && candidates[idx].IsNew && len(candidates[idx].About) > 0 {
			facts++
			about = append(about, candidates[idx].About...)
		}
	}
	return about, facts
}

// newMemberOrigin is the combined origin of a group's new members (external if any is, a speaker
// only when all agree), or nil when the group has none.
func newMemberOrigin(group models.MemoryMergeGroupProposal, candidates []memoryMergeCandidate) *models.MemoryOrigin {
	var origins []models.MemoryOrigin
	for _, idx := range group.MemberIndices {
		if idx < 0 || idx >= len(candidates) || !candidates[idx].IsNew {
			continue
		}
		origins = append(origins, candidates[idx].Origin)
	}
	if len(origins) == 0 {
		return nil
	}
	merged := models.MergeOrigins(origins...)
	return &merged
}

// survivorMayBeRewritten reports whether the fold may reword the survivor and so needs an
// embedding of the canonical content: the canonical content differs (after
// NormalizeContentForDedupe) from the survivor candidate's, and the survivor is not starred.
func survivorMayBeRewritten(group models.MemoryMergeGroupProposal, candidates []memoryMergeCandidate, survivorID uuid.UUID) bool {
	canonical := memoryutil.NormalizeContentForDedupe(group.CanonicalContent)
	if canonical == "" {
		return false
	}
	for _, idx := range group.MemberIndices {
		if idx < 0 || idx >= len(candidates) {
			continue
		}
		c := candidates[idx]
		if c.MemoryID != nil && *c.MemoryID == survivorID {
			return !c.Starred && memoryutil.NormalizeContentForDedupe(c.Content) != canonical
		}
	}
	return false
}

// planLinkGroup returns ok=false (drop / no-op) when the group has fewer than two valid,
// same-scope members after skipping out-of-range indices and cross-scope mismatches.
func planLinkGroup(group models.MemoryMergeGroupProposal, candidates []memoryMergeCandidate) (memoryLinkPlan, bool) {
	if len(group.MemberIndices) < 2 {
		return memoryLinkPlan{}, false
	}
	groupScope := normalizeMemoryScope(group.Scope)
	var existingIDs []uuid.UUID
	var newMembers []memoryLinkNewMemberPlan
	for _, idx := range group.MemberIndices {
		if idx < 0 || idx >= len(candidates) {
			continue
		}
		c := candidates[idx]
		if normalizeMemoryScope(c.Scope) != groupScope {
			continue
		}
		if c.MemoryID != nil {
			existingIDs = append(existingIDs, *c.MemoryID)
			continue
		}
		newMembers = append(newMembers, memoryLinkNewMemberPlan{
			Content:    c.Content,
			Confidence: c.Confidence,
			Origin:     c.Origin,
			About:      c.About,
		})
	}
	if len(existingIDs)+len(newMembers) < 2 {
		return memoryLinkPlan{}, false
	}
	return memoryLinkPlan{
		Group:         group,
		Scope:         groupScope,
		ExistingIDs:   existingIDs,
		NewMembers:    newMembers,
		SourceMembers: sourceMembersForGroup(group, candidates),
	}, true
}
