package memorysave

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// ErrEmptyContent is returned by Save and FileUnderEntities for empty content.
var ErrEmptyContent = errors.New("memory content cannot be empty")

// Store is the datastore surface a save needs. *datastore.Datastore satisfies it.
type Store interface {
	CreateMemory(ctx context.Context, userID uuid.UUID, mem models.Memory, embedding []float32, activePersonalityID uuid.UUID) (*ent.Memory, error)
	GetAgentEntity(ctx context.Context, userID, activePersonalityID uuid.UUID, key string) (*models.AgentEntity, error)
	CreateAgentEntity(ctx context.Context, userID uuid.UUID, w models.AgentEntityWriter, key, body string) (*models.AgentEntity, error)
	UpdateAgentEntity(ctx context.Context, userID uuid.UUID, w models.AgentEntityWriter, key string, change func(body string) (string, error)) (*models.AgentEntity, error)
	// ListVisibleAgentEntities lists the pages the conversation sees (names only), so a page line
	// can link to the ones it mentions.
	ListVisibleAgentEntities(ctx context.Context, userID, activePersonalityID uuid.UUID, prefix string, limit int) ([]*models.AgentEntity, int, error)
	// HasArchivedAgentEntity reports whether a page the conversation would see was deleted by an
	// agent and is still in the archive.
	HasArchivedAgentEntity(ctx context.Context, userID, activePersonalityID uuid.UUID, key string) (bool, error)
}

// knownEntityScanMax bounds how many page names a save reads to link mentions.
const knownEntityScanMax = 500

// Embedder embeds a memory's text for recall.
type Embedder func(ctx context.Context, text string) ([]float32, error)

// Request is one save.
type Request struct {
	UserID uuid.UUID
	ChatID uuid.UUID
	// PersonalityID is the conversation's personality (uuid.Nil for none). It decides which pages
	// are visible and whether new memories and pages are pinned to it.
	PersonalityID uuid.UUID
	Sandboxed     bool
	Content       string
	// Scope is ScopeUser or ScopeChat; anything else is saved as ScopeChat.
	Scope string
	// About names the subjects the fact is about; [[Name]] links in Content are added to them.
	About []string
	// Facts is how many facts were merged into Content (PlanInput.Facts); 0 means one.
	Facts  int
	Origin models.MemoryOrigin
	Source Source
	// UserName is the user's name as the model knows it, and AssistantName the personality's
	// name. A subject naming either gets no page (PlanInput.UserName); both may be "".
	UserName      string
	AssistantName string
}

// Outcome is what happened to one subject's page.
type Outcome struct {
	Name   string `json:"name"`
	Action Action `json:"action"`
	Reason string `json:"reason,omitempty"`
	// Written is the line put on the page, links included; empty when the page was not changed.
	Written string `json:"written,omitempty"`
}

// Result is what a save did.
type Result struct {
	MemoryID uuid.UUID
	Content  string
	Scope    string
	// Entities lists one outcome per subject; empty when the save named none or touched no page.
	Entities []Outcome
	// Note says why no page was touched, when there were subjects but none could be filed.
	Note string
}

// Service stores memories and files them under entity pages (ADR 0x059).
type Service struct {
	store  Store
	embed  Embedder
	logger *zap.Logger
}

// New returns a Service. embed may be nil for a caller that only uses FileUnderEntities.
func New(store Store, embed Embedder, logger *zap.Logger) *Service {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &Service{store: store, embed: embed, logger: logger}
}

// Save stores the memory, then files it under the pages of its subjects. A page that cannot be
// written never fails the save: the memory is stored, and the outcome says the page was skipped.
// The returned error is about the memory only.
func (s *Service) Save(ctx context.Context, req Request) (Result, error) {
	content := strings.TrimSpace(req.Content)
	if content == "" {
		return Result{}, ErrEmptyContent
	}
	req.Content = content
	req.Scope = normalizeScope(req.Scope, req.Sandboxed)
	if s.embed == nil {
		return Result{}, errors.New("memorysave: no embedder configured")
	}
	emb, err := s.embed(ctx, content)
	if err != nil {
		return Result{}, fmt.Errorf("failed to create memory embedding: %w", err)
	}
	mem, err := s.store.CreateMemory(ctx, req.UserID, models.Memory{
		ChatID:  req.ChatID,
		Content: content,
		Scope:   req.Scope,
		// The saver is not asked how sure it is, so this is the "unknown" anchor. Saving on
		// purpose shows the fact matters, not that it is certain.
		Confidence:     models.DefaultMemoryConfidence,
		Provenance:     req.Origin.Provenance.OrDefault(),
		SourceSpeaker:  req.Origin.SpeakerPtr(),
		SourcePlatform: req.Origin.PlatformPtr(),
	}, emb, req.PersonalityID)
	if err != nil {
		return Result{}, fmt.Errorf("failed to create memory: %w", err)
	}
	res := Result{MemoryID: mem.ID, Content: content, Scope: req.Scope}
	res.Entities, res.Note = s.fileUnder(ctx, req)
	return res, nil
}

// FileUnderEntities files a fact under the pages of its subjects without storing a memory, for a
// caller that stored the memory itself (the extraction loop). It returns the outcomes and, when no
// page could be touched at all, the reason.
func (s *Service) FileUnderEntities(ctx context.Context, req Request) ([]Outcome, string, error) {
	req.Content = strings.TrimSpace(req.Content)
	if req.Content == "" {
		return nil, "", ErrEmptyContent
	}
	req.Scope = normalizeScope(req.Scope, req.Sandboxed)
	outcomes, note := s.fileUnder(ctx, req)
	return outcomes, note, nil
}

// Preview returns the routing decision for req against the pages as they are now, without
// writing anything.
func (s *Service) Preview(ctx context.Context, req Request) PlanResult {
	req.Scope = normalizeScope(req.Scope, req.Sandboxed)
	plan, _ := s.plan(ctx, req)
	return plan
}

func normalizeScope(scope string, sandboxed bool) string {
	if sandboxed || scope != ScopeUser {
		return ScopeChat
	}
	return ScopeUser
}

// plan reads the subjects' pages and runs Plan. Keys whose page could not be read are returned
// in failed; their outcome is turned into a skip.
func (s *Service) plan(ctx context.Context, req Request) (PlanResult, map[string]bool) {
	in := PlanInput{
		Content:   req.Content,
		Scope:     req.Scope,
		About:     req.About,
		Facts:     req.Facts,
		Sandboxed: req.Sandboxed,
		External:  req.Origin.External(),
		Pages:     map[string]PageState{},

		UserName:      req.UserName,
		AssistantName: req.AssistantName,
	}
	failed := map[string]bool{}
	// Only read pages when some page could be touched: the cheap checks come first.
	probe := Plan(PlanInput{Content: in.Content, Scope: in.Scope, About: in.About, Facts: in.Facts, Sandboxed: in.Sandboxed, External: in.External,
		UserName: in.UserName, AssistantName: in.AssistantName})
	if probe.NoEntitiesReason != "" || len(probe.Subjects) == 0 {
		return probe, failed
	}
	in.Known = s.knownEntities(ctx, req)
	for _, sub := range probe.Subjects {
		if sub.Key == "" || sub.Action == ActionSkip {
			continue
		}
		e, err := s.store.GetAgentEntity(ctx, req.UserID, req.PersonalityID, sub.Key)
		switch {
		case err == nil:
			in.Pages[sub.Key] = PageStateOf(e)
		case errors.Is(err, datastore.ErrAgentEntityNotFound):
			if req.Source != SourceExtraction {
				continue
			}
			deleted, err := s.store.HasArchivedAgentEntity(ctx, req.UserID, req.PersonalityID, sub.Key)
			if err != nil {
				s.logger.Warn("memorysave: could not check for a deleted entity page", zap.String("user_id", req.UserID.String()), zap.Error(err))
				failed[sub.Key] = true
				continue
			}
			in.Pages[sub.Key] = PageState{Deleted: deleted}
		default:
			s.logger.Warn("memorysave: could not read an entity page", zap.String("user_id", req.UserID.String()), zap.Error(err))
			failed[sub.Key] = true
		}
	}
	return Plan(in), failed
}

// knownEntities are the pages the conversation sees, for linking. A failed read means no automatic
// links to existing pages, never a failed save.
func (s *Service) knownEntities(ctx context.Context, req Request) []KnownEntity {
	rows, _, err := s.store.ListVisibleAgentEntities(ctx, req.UserID, req.PersonalityID, "", knownEntityScanMax)
	if err != nil {
		s.logger.Warn("memorysave: could not list entity pages to link", zap.String("user_id", req.UserID.String()), zap.Error(err))
		return nil
	}
	known := make([]KnownEntity, 0, len(rows))
	for _, e := range rows {
		known = append(known, KnownEntity{Key: e.Key, Title: e.Title})
	}
	return known
}

func (s *Service) fileUnder(ctx context.Context, req Request) ([]Outcome, string) {
	plan, failed := s.plan(ctx, req)
	if plan.NoEntitiesReason != "" {
		return nil, plan.NoEntitiesReason
	}
	w := models.AgentEntityWriter{ActivePersonalityID: req.PersonalityID, ChatID: req.ChatID}
	out := make([]Outcome, 0, len(plan.Subjects))
	for _, sub := range plan.Subjects {
		if failed[sub.Key] {
			sub.Action, sub.Reason = ActionSkip, ReasonWriteFailed
		}
		out = append(out, s.apply(ctx, req, w, sub))
	}
	return out, ""
}

// errUnchanged aborts an append whose fact the page gained since it was planned.
var errUnchanged = errors.New("page already holds the fact")

// apply carries out one subject's plan. A create that loses the name to a concurrent writer
// becomes an append; an append re-checks the page it actually changes.
func (s *Service) apply(ctx context.Context, req Request, w models.AgentEntityWriter, sub SubjectPlan) Outcome {
	o := Outcome{Name: sub.Name, Action: sub.Action, Reason: sub.Reason}
	switch sub.Action {
	case ActionCreate:
		_, err := s.store.CreateAgentEntity(ctx, req.UserID, w, sub.Name, sub.Body)
		if err == nil {
			o.Written = sub.Body
			return o
		}
		if !errors.Is(err, datastore.ErrAgentEntityExists) {
			return s.writeFailed(req, o, err)
		}
		// Someone created the page since it was read: append to it, unless it is the user's.
		e, err := s.store.GetAgentEntity(ctx, req.UserID, req.PersonalityID, sub.Key)
		if err != nil {
			return s.writeFailed(req, o, err)
		}
		if PageStateOf(e).UserCurated {
			return Outcome{Name: sub.Name, Action: ActionSkip, Reason: ReasonUserCurated}
		}
		o.Action = ActionAppend
		return s.appendLine(ctx, req, w, sub, o)
	case ActionAppend:
		return s.appendLine(ctx, req, w, sub, o)
	default:
		return o
	}
}

func (s *Service) appendLine(ctx context.Context, req Request, w models.AgentEntityWriter, sub SubjectPlan, o Outcome) Outcome {
	_, err := s.store.UpdateAgentEntity(ctx, req.UserID, w, sub.Key, func(body string) (string, error) {
		if containsFold(body, strings.TrimPrefix(sub.Body, "- ")) {
			return "", errUnchanged
		}
		return AppendLine(body, sub.Body), nil
	})
	switch {
	case err == nil:
		o.Written = sub.Body
		return o
	case errors.Is(err, errUnchanged):
		return Outcome{Name: sub.Name, Action: ActionUnchanged, Reason: ReasonAlreadyThere}
	case errors.Is(err, models.ErrEntityBodyTooLong):
		return Outcome{Name: sub.Name, Action: ActionSkip, Reason: ReasonPageFull}
	default:
		return s.writeFailed(req, o, err)
	}
}

func (s *Service) writeFailed(req Request, o Outcome, err error) Outcome {
	if !errors.Is(err, datastore.ErrAgentEntityNotFound) && !errors.Is(err, datastore.ErrAgentEntityConflict) {
		s.logger.Error("memorysave: entity page write failed", zap.String("user_id", req.UserID.String()),
			zap.String("source", string(req.Source)), zap.Error(err))
	}
	return Outcome{Name: o.Name, Action: ActionSkip, Reason: ReasonWriteFailed}
}
