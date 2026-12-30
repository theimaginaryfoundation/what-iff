package chat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

func boolPtr(b bool) *bool { return &b }

type fakeStore struct {
	folderFiles               map[string][]uuid.UUID
	getChatFn                 func(ctx context.Context, userID, id uuid.UUID) (*models.Chat, error)
	getChatContextFn          func(ctx context.Context, userID, chatID uuid.UUID) (*models.ChatContext, error)
	updateScratchpadFn        func(ctx context.Context, userID uuid.UUID, personality models.Personality) (*models.Personality, error)
	updateSandboxScratchpadFn func(ctx context.Context, userID, chatID, personalityID uuid.UUID, content string) error
	editSandboxScratchpadFn   func(ctx context.Context, userID, chatID, personalityID uuid.UUID, base, edited string) error
	listChatsFn               func(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.ChatFilters) (*models.PaginatedResponse, error)
	updateChatFn              func(ctx context.Context, userID uuid.UUID, chat models.Chat) (*models.Chat, error)
	markChatMessagesReadFn    func(ctx context.Context, userID, chatID uuid.UUID) (int, error)
	markAllChatMessagesReadFn func(ctx context.Context, userID uuid.UUID) (int, error)
	getModelByNameFn          func(ctx context.Context, name string) (*models.Model, error)
	isFirstChatFn             func(ctx context.Context, userID, chatID uuid.UUID) (bool, error)
	countAllMessagesFn        func(ctx context.Context, userID uuid.UUID, cap int) (int, error)
	deleteChatFn              func(ctx context.Context, userID, id uuid.UUID) error
	listChatAttachmentRefsFn  func(ctx context.Context, userID, chatID uuid.UUID) ([]models.FileAttachment, error)
	referencedKeysFn          func(ctx context.Context, keys []string) (map[string]bool, error)
	existingIDsFn             func(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error)
	createFileAttachmentFn    func(ctx context.Context, userID uuid.UUID, fileAttachment models.FileAttachment) (*models.FileAttachment, error)
	getFileAttachmentFn       func(ctx context.Context, userID, id uuid.UUID) (*models.FileAttachment, error)
	grants                    [][2]uuid.UUID
	listChatMessagesFn        func(ctx context.Context, userID, chatID uuid.UUID, pageNum, pageSize int, filters models.ChatMessageFilters) (*models.PaginatedResponse, error)
	forkChatFn                func(ctx context.Context, userID uuid.UUID, params models.ForkChatParams) (*models.ForkChatResult, error)
	listChatBranchesFn        func(ctx context.Context, userID, chatID uuid.UUID) ([]models.ChatBranchSummary, error)
	getChatNameFn             func(ctx context.Context, userID, chatID uuid.UUID) (string, error)
	branchOmitsFn             func(ctx context.Context, userID, branchID, parentID uuid.UUID) (bool, error)
}

func (f *fakeStore) BranchOmitsParentHistory(ctx context.Context, userID, branchID, parentID uuid.UUID) (bool, error) {
	if f.branchOmitsFn != nil {
		return f.branchOmitsFn(ctx, userID, branchID, parentID)
	}
	return false, nil
}

func (f *fakeStore) ForkChat(ctx context.Context, userID uuid.UUID, params models.ForkChatParams) (*models.ForkChatResult, error) {
	if f.forkChatFn != nil {
		return f.forkChatFn(ctx, userID, params)
	}
	return nil, errors.New("not implemented")
}
func (f *fakeStore) ListChatBranches(ctx context.Context, userID, chatID uuid.UUID) ([]models.ChatBranchSummary, error) {
	if f.listChatBranchesFn != nil {
		return f.listChatBranchesFn(ctx, userID, chatID)
	}
	return nil, errors.New("not implemented")
}
func (f *fakeStore) GetChatName(ctx context.Context, userID, chatID uuid.UUID) (string, error) {
	if f.getChatNameFn != nil {
		return f.getChatNameFn(ctx, userID, chatID)
	}
	return "", errors.New("not implemented")
}

func (f *fakeStore) CreateChat(ctx context.Context, userID uuid.UUID, chat models.Chat) (*models.Chat, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeStore) ListChats(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.ChatFilters) (*models.PaginatedResponse, error) {
	if f.listChatsFn != nil {
		return f.listChatsFn(ctx, userID, pageNum, pageSize, filters)
	}
	return nil, errors.New("not implemented")
}
func (f *fakeStore) GetChat(ctx context.Context, userID, id uuid.UUID) (*models.Chat, error) {
	return f.getChatFn(ctx, userID, id)
}
func (f *fakeStore) UpdateChat(ctx context.Context, userID uuid.UUID, chat models.Chat) (*models.Chat, error) {
	return f.updateChatFn(ctx, userID, chat)
}
func (f *fakeStore) DeleteChat(ctx context.Context, userID, id uuid.UUID) error {
	if f.deleteChatFn != nil {
		return f.deleteChatFn(ctx, userID, id)
	}
	return errors.New("not implemented")
}
func (f *fakeStore) ListChatFileAttachmentObjectRefs(ctx context.Context, userID, chatID uuid.UUID) ([]models.FileAttachment, error) {
	if f.listChatAttachmentRefsFn != nil {
		return f.listChatAttachmentRefsFn(ctx, userID, chatID)
	}
	return nil, nil
}
func (f *fakeStore) ExistingFileAttachmentIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	if f.existingIDsFn != nil {
		return f.existingIDsFn(ctx, ids)
	}
	return map[uuid.UUID]bool{}, nil
}
func (f *fakeStore) ReferencedFileAttachmentKeys(ctx context.Context, keys []string) (map[string]bool, error) {
	if f.referencedKeysFn != nil {
		return f.referencedKeysFn(ctx, keys)
	}
	return map[string]bool{}, nil
}
func (f *fakeStore) ListChatMessages(ctx context.Context, userID, chatID uuid.UUID, pageNum, pageSize int, filters models.ChatMessageFilters) (*models.PaginatedResponse, error) {
	if f.listChatMessagesFn != nil {
		return f.listChatMessagesFn(ctx, userID, chatID, pageNum, pageSize, filters)
	}
	return nil, errors.New("not implemented")
}
func (f *fakeStore) ListChatMessagesBefore(ctx context.Context, userID, chatID uuid.UUID, beforeSentAt time.Time, beforeID uuid.UUID, pageSize int, filters models.ChatMessageFilters) (*models.PaginatedResponse, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeStore) GetChatMessage(ctx context.Context, userID, messageID uuid.UUID) (*models.ChatMessage, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeStore) MarkChatMessagesRead(ctx context.Context, userID, chatID uuid.UUID) (int, error) {
	if f.markChatMessagesReadFn != nil {
		return f.markChatMessagesReadFn(ctx, userID, chatID)
	}
	return 0, errors.New("not implemented")
}
func (f *fakeStore) MarkAllChatMessagesRead(ctx context.Context, userID uuid.UUID) (int, error) {
	if f.markAllChatMessagesReadFn != nil {
		return f.markAllChatMessagesReadFn(ctx, userID)
	}
	return 0, errors.New("not implemented")
}
func (f *fakeStore) CreateFileAttachment(ctx context.Context, userID uuid.UUID, fileAttachment models.FileAttachment) (*models.FileAttachment, error) {
	if f.createFileAttachmentFn != nil {
		return f.createFileAttachmentFn(ctx, userID, fileAttachment)
	}
	return nil, errors.New("not implemented")
}
func (f *fakeStore) GetFileAttachment(ctx context.Context, userID, id uuid.UUID) (*models.FileAttachment, error) {
	if f.getFileAttachmentFn != nil {
		return f.getFileAttachmentFn(ctx, userID, id)
	}
	return nil, errors.New("not implemented")
}
func (f *fakeStore) GrantFileEdit(_ context.Context, _, chatID, fileID uuid.UUID) (models.FileEditGrantChange, error) {
	f.grants = append(f.grants, [2]uuid.UUID{chatID, fileID})
	return models.FileEditGrantChange{ChatID: chatID, FileID: fileID, Created: true}, nil
}
func (f *fakeStore) UndoFileEditGrant(ctx context.Context, userID uuid.UUID, change models.FileEditGrantChange) error {
	if change.Created {
		return f.RevokeFileEdit(ctx, userID, change.ChatID, change.FileID)
	}
	return nil
}
func (f *fakeStore) PageFilesWithin(_ context.Context, _ uuid.UUID, folder string, ids []uuid.UUID, limit int) ([]uuid.UUID, error) {
	in := map[uuid.UUID]bool{}
	for _, id := range f.folderFiles[folder] {
		in[id] = true
	}
	var out []uuid.UUID
	for _, id := range ids {
		if in[id] && len(out) < limit {
			out = append(out, id)
		}
	}
	return out, nil
}
func (f *fakeStore) GrantFileEdits(ctx context.Context, userID, chatID uuid.UUID, ids []uuid.UUID) ([]models.FileEditGrantChange, error) {
	var out []models.FileEditGrantChange
	for _, id := range ids {
		change, err := f.GrantFileEdit(ctx, userID, chatID, id)
		if err != nil {
			return out, err
		}
		out = append(out, change)
	}
	return out, nil
}
func (f *fakeStore) ListFileEditGrants(_ context.Context, _, chatID uuid.UUID) ([]models.FileEditGrant, error) {
	var out []models.FileEditGrant
	for _, g := range f.grants {
		if g[0] == chatID {
			out = append(out, models.FileEditGrant{FileID: g[1]})
		}
	}
	return out, nil
}
func (f *fakeStore) HasFileEditGrant(_ context.Context, _, chatID, fileID uuid.UUID) (bool, error) {
	for _, g := range f.grants {
		if g == [2]uuid.UUID{chatID, fileID} {
			return true, nil
		}
	}
	return false, nil
}
func (f *fakeStore) RevokeFileEdit(_ context.Context, _, chatID, fileID uuid.UUID) error {
	kept := f.grants[:0]
	for _, g := range f.grants {
		if g != [2]uuid.UUID{chatID, fileID} {
			kept = append(kept, g)
		}
	}
	f.grants = kept
	return nil
}
func (f *fakeStore) DeleteFileAttachment(ctx context.Context, userID, id uuid.UUID) error {
	return errors.New("not implemented")
}
func (f *fakeStore) SetFileAttachmentS3Key(ctx context.Context, userID, id uuid.UUID, s3Key string) error {
	return nil
}
func (f *fakeStore) GetAvailableRituals(ctx context.Context, userID, chatID uuid.UUID, pageNum, pageSize int, filters models.RitualFilters) (*models.PaginatedResponse, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeStore) ListChatLoadedSkillIDs(context.Context, uuid.UUID, uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}

func (f *fakeStore) RemoveChatLoadedSkills(context.Context, uuid.UUID, uuid.UUID, []uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}

func (f *fakeStore) GetRitualsByIDs(context.Context, uuid.UUID, []uuid.UUID) ([]*models.Ritual, error) {
	return nil, nil
}

func (f *fakeStore) ListChatMCPServers(ctx context.Context, userID, chatID uuid.UUID) ([]*models.MCPServer, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeStore) ListAvailableChatMCPServers(ctx context.Context, userID, chatID uuid.UUID, pageNum, pageSize int, filters models.MCPServerFilters) (*models.PaginatedResponse, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeStore) AddMCPServerToChat(ctx context.Context, userID, chatID, mcpServerID uuid.UUID) error {
	return errors.New("not implemented")
}
func (f *fakeStore) RemoveMCPServerFromChat(ctx context.Context, userID, chatID, mcpServerID uuid.UUID) error {
	return errors.New("not implemented")
}
func (f *fakeStore) ListDefaultEnabledMCPServers(ctx context.Context, userID uuid.UUID) ([]*models.MCPServer, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeStore) ExportChat(ctx context.Context, userID, chatID uuid.UUID, w io.Writer) error {
	return errors.New("not implemented")
}
func (f *fakeStore) GetModelByName(ctx context.Context, name string) (*models.Model, error) {
	if f.getModelByNameFn != nil {
		return f.getModelByNameFn(ctx, name)
	}
	return nil, errors.New("not implemented")
}
func (f *fakeStore) IsFirstChat(ctx context.Context, userID, chatID uuid.UUID) (bool, error) {
	if f.isFirstChatFn != nil {
		return f.isFirstChatFn(ctx, userID, chatID)
	}
	return false, errors.New("not implemented")
}
func (f *fakeStore) CountAllChatMessages(ctx context.Context, userID uuid.UUID, cap int) (int, error) {
	if f.countAllMessagesFn != nil {
		return f.countAllMessagesFn(ctx, userID, cap)
	}
	return 0, errors.New("not implemented")
}
func (f *fakeStore) GetChatContext(ctx context.Context, userID, chatID uuid.UUID) (*models.ChatContext, error) {
	if f.getChatContextFn != nil {
		return f.getChatContextFn(ctx, userID, chatID)
	}
	return nil, errors.New("not implemented")
}
func (f *fakeStore) UpdatePersonalityScratchpad(ctx context.Context, userID uuid.UUID, personality models.Personality) (*models.Personality, error) {
	if f.updateScratchpadFn != nil {
		return f.updateScratchpadFn(ctx, userID, personality)
	}
	return nil, errors.New("not implemented")
}
func (f *fakeStore) EditSandboxScratchpad(ctx context.Context, userID, chatID, personalityID uuid.UUID, base, edited string) error {
	if f.editSandboxScratchpadFn != nil {
		return f.editSandboxScratchpadFn(ctx, userID, chatID, personalityID, base, edited)
	}
	return errors.New("not implemented")
}
func (f *fakeStore) UpdateSandboxScratchpad(ctx context.Context, userID, chatID, personalityID uuid.UUID, content string) error {
	if f.updateSandboxScratchpadFn != nil {
		return f.updateSandboxScratchpadFn(ctx, userID, chatID, personalityID, content)
	}
	return errors.New("not implemented")
}
func (f *fakeStore) GetUserByID(ctx context.Context, userID uuid.UUID) (*models.UserResponse, error) {
	return nil, errors.New("not implemented")
}

func (f *fakeStore) SetChatMessageBookmarked(ctx context.Context, userID, messageID uuid.UUID, bookmarked bool) (*models.ChatMessage, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeStore) ListBackgroundNotices(ctx context.Context, userID, chatID uuid.UUID) ([]models.BackgroundNotice, error) {
	return nil, nil
}

func (f *fakeStore) ListChatExpressionCandidateJobs(ctx context.Context, userID, chatID uuid.UUID, limit int) ([]*models.Job, error) {
	return nil, nil
}

func (f *fakeStore) DismissBackgroundNotice(ctx context.Context, userID, chatID, id uuid.UUID) error {
	return nil
}

func (f *fakeStore) ListChatMessageBookmarks(ctx context.Context, userID, chatID uuid.UUID) ([]*models.ChatMessage, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeStore) FindLatestActiveChatMessageJob(ctx context.Context, userID, userMessageID uuid.UUID) (*models.Job, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeStore) FindActiveTurnJobForChat(ctx context.Context, userID, chatID uuid.UUID) (*models.Job, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeStore) ImportChats(ctx context.Context, userID uuid.UUID, convs []models.ImportConversation, onProgress func(imported, skipped int)) (*models.ImportResult, error) {
	return nil, errors.New("not implemented")
}
func (f *fakeStore) AuditChatImport(ctx context.Context, userID uuid.UUID, message string, metadata map[string]any) {
}
func (f *fakeStore) CreateJob(ctx context.Context, userID uuid.UUID, jobModel models.Job) (*models.Job, error) {
	jobModel.ID = uuid.New()
	return &jobModel, nil
}
func (f *fakeStore) UpdateJobStatus(ctx context.Context, userID, id uuid.UUID, status models.JobStatus, errorMsg string) (*models.Job, error) {
	return &models.Job{ID: id, Status: status, Error: errorMsg}, nil
}
func (f *fakeStore) UpdateJobProgress(ctx context.Context, userID, id uuid.UUID, progress string) error {
	return nil
}

func TestListChats_TrimsSearchFilter(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	var gotFilters models.ChatFilters

	store := &fakeStore{
		listChatsFn: func(ctx context.Context, uid uuid.UUID, pageNum, pageSize int, filters models.ChatFilters) (*models.PaginatedResponse, error) {
			if uid != userID {
				t.Fatalf("unexpected userID: got %s want %s", uid, userID)
			}
			gotFilters = filters
			return &models.PaginatedResponse{
				Results:    []any{},
				TotalCount: 0,
				Page:       pageNum,
			}, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodGet, "/chat?search=%20%20checkpoint%20%20", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if gotFilters.Query == nil || *gotFilters.Query != "checkpoint" {
		t.Fatalf("expected trimmed search filter, got %#v", gotFilters.Query)
	}
}

func TestGetChatMessages_IncludeTotalParam(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		query    string
		wantSkip bool
	}{
		{query: "", wantSkip: false},
		{query: "&include_total=true", wantSkip: false},
		{query: "&include_total=false", wantSkip: true},
	} {
		userID, chatID := uuid.New(), uuid.New()
		var gotFilters models.ChatMessageFilters
		store := &fakeStore{
			listChatMessagesFn: func(ctx context.Context, uid, cid uuid.UUID, pageNum, pageSize int, filters models.ChatMessageFilters) (*models.PaginatedResponse, error) {
				gotFilters = filters
				return &models.PaginatedResponse{Results: []any{}, Page: pageNum}, nil
			},
		}
		h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
		router := mux.NewRouter()
		h.RegisterRoutes(router)

		req := httptest.NewRequest(http.MethodGet, "/chat/"+chatID.String()+"/chat-message?page=1"+tc.query, nil)
		req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("%q: expected status %d, got %d: %s", tc.query, http.StatusOK, w.Code, w.Body.String())
		}
		if gotFilters.SkipTotal != tc.wantSkip {
			t.Fatalf("%q: SkipTotal = %v, want %v", tc.query, gotFilters.SkipTotal, tc.wantSkip)
		}
	}
}

func TestListChats_ParsesAdvancedFilters(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	personalityID := uuid.New()
	var gotFilters models.ChatFilters

	store := &fakeStore{
		listChatsFn: func(ctx context.Context, uid uuid.UUID, pageNum, pageSize int, filters models.ChatFilters) (*models.PaginatedResponse, error) {
			gotFilters = filters
			return &models.PaginatedResponse{
				Results:    []any{},
				TotalCount: 0,
				Page:       pageNum,
			}, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodGet, "/chat?personality_id="+personalityID.String()+"&is_favorite=true&tag=important", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if gotFilters.PersonalityID == nil || *gotFilters.PersonalityID != personalityID {
		t.Fatalf("expected parsed personality_id filter, got %#v", gotFilters.PersonalityID)
	}
	if gotFilters.IsFavorite == nil || !*gotFilters.IsFavorite {
		t.Fatalf("expected parsed is_favorite filter, got %#v", gotFilters.IsFavorite)
	}
	if gotFilters.Tag == nil || *gotFilters.Tag != "important" {
		t.Fatalf("expected parsed tag filter, got %#v", gotFilters.Tag)
	}
}

func TestListChats_ParsesArchivedFilter(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	var gotFilters models.ChatFilters

	store := &fakeStore{
		listChatsFn: func(ctx context.Context, uid uuid.UUID, pageNum, pageSize int, filters models.ChatFilters) (*models.PaginatedResponse, error) {
			gotFilters = filters
			return &models.PaginatedResponse{
				Results:    []any{},
				TotalCount: 0,
				Page:       pageNum,
			}, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodGet, "/chat?archived=true", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if gotFilters.Archived == nil || !*gotFilters.Archived {
		t.Fatalf("expected archived=true filter, got %#v", gotFilters.Archived)
	}
}

func TestListChats_HasMessagesFilter(t *testing.T) {
	t.Parallel()

	for query, want := range map[string]int{"?has_messages=true": http.StatusOK, "": http.StatusOK, "?has_messages=maybe": http.StatusBadRequest} {
		t.Run(query, func(t *testing.T) {
			var got *models.ChatFilters
			store := &fakeStore{
				listChatsFn: func(_ context.Context, _ uuid.UUID, pageNum, _ int, filters models.ChatFilters) (*models.PaginatedResponse, error) {
					got = &filters
					return &models.PaginatedResponse{Results: []any{}, Page: pageNum}, nil
				},
			}
			router := mux.NewRouter()
			NewHandler(store, zap.NewNop(), nil, HandlerConfig{}).RegisterRoutes(router)
			req := httptest.NewRequest(http.MethodGet, "/chat"+query, nil)
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New()))
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			if w.Code != want {
				t.Fatalf("%q: expected status %d, got %d: %s", query, want, w.Code, w.Body.String())
			}
			if (got != nil) != (want == http.StatusOK) {
				t.Fatalf("%q: ListChats called = %v", query, got != nil)
			}
			if got != nil && (got.HasMessages != nil && *got.HasMessages) != (query == "?has_messages=true") {
				t.Fatalf("%q: got has_messages %v", query, got.HasMessages)
			}
		})
	}
}

func TestListChats_InvalidArchivedQuery(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	store := &fakeStore{
		listChatsFn: func(ctx context.Context, uid uuid.UUID, pageNum, pageSize int, filters models.ChatFilters) (*models.PaginatedResponse, error) {
			t.Fatal("ListChats should not be called when archived param is invalid")
			return nil, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodGet, "/chat?archived=maybe", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
}

func TestPatchChat_UpdatesArchived(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	chatID := uuid.New()
	existing := &models.Chat{ID: chatID, UserID: userID, Name: "Original", Archived: boolPtr(false)}

	var gotUpdate models.Chat
	store := &fakeStore{
		getChatFn: func(ctx context.Context, uid, id uuid.UUID) (*models.Chat, error) {
			return existing, nil
		},
		updateChatFn: func(ctx context.Context, uid uuid.UUID, chat models.Chat) (*models.Chat, error) {
			gotUpdate = chat
			out := chat
			out.Archived = boolPtr(true)
			return &out, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String(), strings.NewReader(`{"archived":true}`))
	req = mux.SetURLVars(req, map[string]string{"id": chatID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if gotUpdate.Archived == nil || !*gotUpdate.Archived {
		t.Fatalf("expected UpdateChat with Archived=true, got %#v", gotUpdate.Archived)
	}
}

func TestPatchChat_OmittedArchivedPreservesInUpdate(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	chatID := uuid.New()
	existing := &models.Chat{ID: chatID, UserID: userID, Name: "Old", Archived: boolPtr(true)}

	var gotUpdate models.Chat
	store := &fakeStore{
		getChatFn: func(ctx context.Context, uid, id uuid.UUID) (*models.Chat, error) {
			return existing, nil
		},
		updateChatFn: func(ctx context.Context, uid uuid.UUID, chat models.Chat) (*models.Chat, error) {
			gotUpdate = chat
			return &chat, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String(), strings.NewReader(`{"name":"New Name"}`))
	req = mux.SetURLVars(req, map[string]string{"id": chatID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if gotUpdate.Archived == nil || !*gotUpdate.Archived {
		t.Fatalf("expected archived to remain true when PATCH omits archived, got %#v", gotUpdate.Archived)
	}
	if gotUpdate.Name != "New Name" {
		t.Fatalf("expected name updated, got %q", gotUpdate.Name)
	}
}

func TestUpdateChat_PreservesPersonalityWhenOmitted(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	chatID := uuid.New()
	personalityID := uuid.New()

	existing := &models.Chat{
		ID:            chatID,
		UserID:        userID,
		Name:          "Original",
		PersonalityID: personalityID,
	}

	var gotUpdate models.Chat
	store := &fakeStore{
		getChatFn: func(ctx context.Context, uid, id uuid.UUID) (*models.Chat, error) {
			if uid != userID || id != chatID {
				t.Fatalf("unexpected GetChat args: uid=%s id=%s", uid, id)
			}
			return existing, nil
		},
		updateChatFn: func(ctx context.Context, uid uuid.UUID, chat models.Chat) (*models.Chat, error) {
			gotUpdate = chat
			return &chat, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPut, "/chat/"+chatID.String(), strings.NewReader(`{"name":"Renamed"}`))
	req = mux.SetURLVars(req, map[string]string{"id": chatID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	if gotUpdate.PersonalityID != personalityID {
		t.Fatalf("expected personality_id to be preserved (%s), got %s", personalityID, gotUpdate.PersonalityID)
	}
	if gotUpdate.IsFavorite != nil {
		t.Fatalf("expected is_favorite to be omitted for datastore when not in request, got %#v", gotUpdate.IsFavorite)
	}

	var resp models.Chat
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.PersonalityID != personalityID {
		t.Fatalf("expected response personality_id to be preserved (%s), got %s", personalityID, resp.PersonalityID)
	}
}

func TestPatchChat_PreservesPersonalityWhenOmitted(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	chatID := uuid.New()
	personalityID := uuid.New()

	existing := &models.Chat{
		ID:            chatID,
		UserID:        userID,
		Name:          "Original",
		PersonalityID: personalityID,
	}

	var gotUpdate models.Chat
	store := &fakeStore{
		getChatFn: func(ctx context.Context, uid, id uuid.UUID) (*models.Chat, error) {
			return existing, nil
		},
		updateChatFn: func(ctx context.Context, uid uuid.UUID, chat models.Chat) (*models.Chat, error) {
			gotUpdate = chat
			return &chat, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String(), strings.NewReader(`{"name":"Renamed"}`))
	req = mux.SetURLVars(req, map[string]string{"id": chatID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	if gotUpdate.PersonalityID != personalityID {
		t.Fatalf("expected personality_id to be preserved (%s), got %s", personalityID, gotUpdate.PersonalityID)
	}
	if gotUpdate.IsFavorite != nil {
		t.Fatalf("expected is_favorite to be omitted for datastore when not in request, got %#v", gotUpdate.IsFavorite)
	}
}

func TestPatchChat_CanClearPersonality(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	chatID := uuid.New()
	personalityID := uuid.New()

	existing := &models.Chat{
		ID:            chatID,
		UserID:        userID,
		Name:          "Original",
		PersonalityID: personalityID,
	}

	var gotUpdate models.Chat
	store := &fakeStore{
		getChatFn: func(ctx context.Context, uid, id uuid.UUID) (*models.Chat, error) {
			return existing, nil
		},
		updateChatFn: func(ctx context.Context, uid uuid.UUID, chat models.Chat) (*models.Chat, error) {
			gotUpdate = chat
			return &chat, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String(), strings.NewReader(`{"personality_id":"00000000-0000-0000-0000-000000000000"}`))
	req = mux.SetURLVars(req, map[string]string{"id": chatID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	if gotUpdate.PersonalityID != uuid.Nil {
		t.Fatalf("expected personality_id to be cleared (nil UUID), got %s", gotUpdate.PersonalityID)
	}
}

func TestPatchChat_ActiveMoodPatchPreservesAutoPolicyWhenOmitted(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	chatID := uuid.New()
	personalityID := uuid.New()
	moodID := uuid.New()

	existing := &models.Chat{
		ID:            chatID,
		UserID:        userID,
		Name:          "Original",
		PersonalityID: personalityID,
		IsAutoMood:    true,
	}

	var gotUpdate models.Chat
	store := &fakeStore{
		getChatFn: func(ctx context.Context, uid, id uuid.UUID) (*models.Chat, error) {
			return existing, nil
		},
		updateChatFn: func(ctx context.Context, uid uuid.UUID, chat models.Chat) (*models.Chat, error) {
			gotUpdate = chat
			return &chat, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String(), strings.NewReader(`{"active_mood_id":"`+moodID.String()+`"}`))
	req = mux.SetURLVars(req, map[string]string{"id": chatID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	if gotUpdate.ActiveMoodID == nil || *gotUpdate.ActiveMoodID != moodID {
		t.Fatalf("expected active_mood_id to be set to %s", moodID)
	}
	if !gotUpdate.IsAutoMood {
		t.Fatalf("expected is_auto_mood to remain true when omitted")
	}
}

func TestPatchChat_ClearActiveMoodForcesAutoPolicy(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	chatID := uuid.New()
	personalityID := uuid.New()
	moodID := uuid.New()

	existing := &models.Chat{
		ID:            chatID,
		UserID:        userID,
		Name:          "Original",
		PersonalityID: personalityID,
		ActiveMoodID:  &moodID,
		IsAutoMood:    false,
	}

	var gotUpdate models.Chat
	store := &fakeStore{
		getChatFn: func(ctx context.Context, uid, id uuid.UUID) (*models.Chat, error) {
			return existing, nil
		},
		updateChatFn: func(ctx context.Context, uid uuid.UUID, chat models.Chat) (*models.Chat, error) {
			gotUpdate = chat
			return &chat, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String(), strings.NewReader(`{"clear_active_mood":true}`))
	req = mux.SetURLVars(req, map[string]string{"id": chatID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	if gotUpdate.ActiveMoodID != nil {
		t.Fatalf("expected active_mood_id to be cleared")
	}
	if !gotUpdate.IsAutoMood {
		t.Fatalf("expected clear_active_mood to force is_auto_mood=true")
	}
}

func TestPatchChat_PersonalityChangeResetsPinnedMood(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	chatID := uuid.New()
	oldPersonalityID := uuid.New()
	newPersonalityID := uuid.New()
	moodID := uuid.New()

	// Existing thread has a mood pinned under the previous personality.
	existing := &models.Chat{
		ID:            chatID,
		UserID:        userID,
		Name:          "Original",
		PersonalityID: oldPersonalityID,
		ActiveMoodID:  &moodID,
		IsAutoMood:    false,
	}

	var gotUpdate models.Chat
	store := &fakeStore{
		getChatFn: func(ctx context.Context, uid, id uuid.UUID) (*models.Chat, error) {
			return existing, nil
		},
		updateChatFn: func(ctx context.Context, uid uuid.UUID, chat models.Chat) (*models.Chat, error) {
			gotUpdate = chat
			return &chat, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String(), strings.NewReader(`{"personality_id":"`+newPersonalityID.String()+`"}`))
	req = mux.SetURLVars(req, map[string]string{"id": chatID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if gotUpdate.PersonalityID != newPersonalityID {
		t.Fatalf("expected personality switched to %s, got %s", newPersonalityID, gotUpdate.PersonalityID)
	}
	if gotUpdate.ActiveMoodID != nil {
		t.Fatalf("expected pinned mood cleared when personality changes, got %s", gotUpdate.ActiveMoodID)
	}
	if !gotUpdate.IsAutoMood {
		t.Fatalf("expected is_auto_mood forced true when personality changes")
	}
}

// PUT cannot name a mood, so a personality change must drop the pinned one for it too.
func TestUpdateChat_PersonalityChangeResetsPinnedMood(t *testing.T) {
	t.Parallel()

	chatID := uuid.New()
	newPersonalityID, pinnedMoodID := uuid.New(), uuid.New()
	var saved models.Chat
	h := NewHandler(&fakeStore{
		getChatFn: func(_ context.Context, _, id uuid.UUID) (*models.Chat, error) {
			return &models.Chat{ID: id, Name: "before", PersonalityID: uuid.New(), ActiveMoodID: &pinnedMoodID}, nil
		},
		updateChatFn: func(_ context.Context, _ uuid.UUID, chat models.Chat) (*models.Chat, error) {
			saved = chat
			return &chat, nil
		},
	}, zap.NewNop(), nil, HandlerConfig{})

	rr := serveChatUpdate(h, http.MethodPut, chatID, `{"name":"after","personality_id":"`+newPersonalityID.String()+`"}`)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", rr.Code, rr.Body.String())
	}
	if saved.PersonalityID != newPersonalityID || saved.ActiveMoodID != nil || !saved.IsAutoMood {
		t.Fatalf("expected the new personality with an automatic mood, got %+v", saved)
	}
}

// A turn running meanwhile may have stored a newer time than the one loaded here.
func TestChatUpdate_OmittedLastMessageTimeIsNotWrittenBack(t *testing.T) {
	t.Parallel()

	loaded := time.Now()
	var saved models.Chat
	h := NewHandler(&fakeStore{
		getChatFn: func(_ context.Context, _, id uuid.UUID) (*models.Chat, error) {
			return &models.Chat{ID: id, Name: "before", LastMessageTime: &loaded}, nil
		},
		updateChatFn: func(_ context.Context, _ uuid.UUID, chat models.Chat) (*models.Chat, error) {
			saved = chat
			return &chat, nil
		},
	}, zap.NewNop(), nil, HandlerConfig{})

	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		rr := serveChatUpdate(h, method, uuid.New(), `{"name":"after"}`)
		if rr.Code != http.StatusOK || saved.Name != "after" {
			t.Fatalf("%s: expected the rename to be saved, got %d body=%s", method, rr.Code, rr.Body.String())
		}
		if saved.LastMessageTime != nil {
			t.Fatalf("%s: expected the omitted time to be left alone, got %v", method, saved.LastMessageTime)
		}
	}
}

func TestChatUpdate_UnavailableModelIsBadRequest(t *testing.T) {
	t.Parallel()

	h := NewHandler(&fakeStore{
		getChatFn: func(_ context.Context, _, id uuid.UUID) (*models.Chat, error) {
			return &models.Chat{ID: id, Name: "before"}, nil
		},
		updateChatFn: func(context.Context, uuid.UUID, models.Chat) (*models.Chat, error) {
			return nil, datastore.ErrModelNotFound
		},
	}, zap.NewNop(), nil, HandlerConfig{})

	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		rr := serveChatUpdate(h, method, uuid.New(), `{"name":"after","model_id":"`+uuid.NewString()+`"}`)
		if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "model is not available") {
			t.Fatalf("%s: expected a 400 naming the model, got %d body=%s", method, rr.Code, rr.Body.String())
		}
	}
}

// The limit is in characters, so a name in any script gets the same length.
func TestChatNames_AreLimitedInCharacters(t *testing.T) {
	t.Parallel()

	store := &fakeStore{
		getChatFn: func(_ context.Context, _, id uuid.UUID) (*models.Chat, error) {
			return &models.Chat{ID: id, Name: "before"}, nil
		},
		updateChatFn: func(_ context.Context, _ uuid.UUID, chat models.Chat) (*models.Chat, error) {
			return &chat, nil
		},
	}
	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	fits := strings.Repeat("漢", models.MaxChatNameRunes)
	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		if rr := serveChatUpdate(h, method, uuid.New(), `{"name":"`+fits+`"}`); rr.Code != http.StatusOK {
			t.Fatalf("%s: a name at the limit: got %d body=%s", method, rr.Code, rr.Body.String())
		}
		rr := serveChatUpdate(h, method, uuid.New(), `{"name":"`+fits+`漢"}`)
		if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), chatNameTooLong) {
			t.Fatalf("%s: a name over the limit: got %d body=%s", method, rr.Code, rr.Body.String())
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/api/chat", strings.NewReader(`{"name":"`+fits+`漢"}`))
	rr := httptest.NewRecorder()
	h.CreateChat(rr, req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New())))
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), chatNameTooLong) {
		t.Fatalf("create: a name over the limit: got %d body=%s", rr.Code, rr.Body.String())
	}
}

func serveChatUpdate(h *Handler, method string, chatID uuid.UUID, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/chat/"+chatID.String(), strings.NewReader(body))
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New()))
	req = mux.SetURLVars(req, map[string]string{"id": chatID.String()})
	rr := httptest.NewRecorder()
	if method == http.MethodPut {
		h.UpdateChat(rr, req)
	} else {
		h.PatchChat(rr, req)
	}
	return rr
}

func TestPatchChat_PersonalityChangeKeepsExplicitMood(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	chatID := uuid.New()
	oldPersonalityID := uuid.New()
	newPersonalityID := uuid.New()
	oldMoodID := uuid.New()
	newMoodID := uuid.New()

	existing := &models.Chat{
		ID:            chatID,
		UserID:        userID,
		Name:          "Original",
		PersonalityID: oldPersonalityID,
		ActiveMoodID:  &oldMoodID,
		IsAutoMood:    false,
	}

	var gotUpdate models.Chat
	store := &fakeStore{
		getChatFn: func(ctx context.Context, uid, id uuid.UUID) (*models.Chat, error) {
			return existing, nil
		},
		updateChatFn: func(ctx context.Context, uid uuid.UUID, chat models.Chat) (*models.Chat, error) {
			gotUpdate = chat
			return &chat, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	body := `{"personality_id":"` + newPersonalityID.String() + `","active_mood_id":"` + newMoodID.String() + `"}`
	req := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String(), strings.NewReader(body))
	req = mux.SetURLVars(req, map[string]string{"id": chatID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
	if gotUpdate.ActiveMoodID == nil || *gotUpdate.ActiveMoodID != newMoodID {
		t.Fatalf("expected explicit mood %s preserved on personality change, got %v", newMoodID, gotUpdate.ActiveMoodID)
	}
}

func TestPatchChatContext_Success(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	chatID := uuid.New()
	personalityID := uuid.New()
	expectedScratchpad := "context marker"

	store := &fakeStore{
		getChatFn: func(ctx context.Context, uid, id uuid.UUID) (*models.Chat, error) {
			return &models.Chat{ID: chatID, UserID: userID, PersonalityID: personalityID}, nil
		},
		updateScratchpadFn: func(ctx context.Context, uid uuid.UUID, personality models.Personality) (*models.Personality, error) {
			if personality.ID != personalityID {
				t.Fatalf("unexpected personality id: %s", personality.ID)
			}
			if personality.Scratchpad != expectedScratchpad {
				t.Fatalf("unexpected scratchpad: %q", personality.Scratchpad)
			}
			return &models.Personality{ID: personalityID, Scratchpad: personality.Scratchpad}, nil
		},
		getChatContextFn: func(ctx context.Context, uid, id uuid.UUID) (*models.ChatContext, error) {
			return &models.ChatContext{
				ChatID:           chatID,
				ActiveScratchpad: expectedScratchpad,
				Summary:          "summary",
			}, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String()+"/context", strings.NewReader(`{"active_scratchpad":"`+expectedScratchpad+`"}`))
	req = mux.SetURLVars(req, map[string]string{"id": chatID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}

	var resp models.ChatContext
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.ActiveScratchpad != expectedScratchpad {
		t.Fatalf("unexpected active_scratchpad: %q", resp.ActiveScratchpad)
	}
}

func TestPatchChatContext_CanClearScratchpad(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	chatID := uuid.New()
	personalityID := uuid.New()

	store := &fakeStore{
		getChatFn: func(ctx context.Context, uid, id uuid.UUID) (*models.Chat, error) {
			return &models.Chat{ID: chatID, UserID: userID, PersonalityID: personalityID}, nil
		},
		updateScratchpadFn: func(ctx context.Context, uid uuid.UUID, personality models.Personality) (*models.Personality, error) {
			if personality.Scratchpad != "" {
				t.Fatalf("expected empty scratchpad for clear flow, got %q", personality.Scratchpad)
			}
			return &models.Personality{ID: personalityID, Scratchpad: ""}, nil
		},
		getChatContextFn: func(ctx context.Context, uid, id uuid.UUID) (*models.ChatContext, error) {
			return &models.ChatContext{ChatID: chatID, ActiveScratchpad: "", Summary: "summary"}, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String()+"/context", strings.NewReader(`{"active_scratchpad":""}`))
	req = mux.SetURLVars(req, map[string]string{"id": chatID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, w.Code, w.Body.String())
	}
}

func TestPatchChat_RejectsTooManyTags(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	chatID := uuid.New()
	existing := &models.Chat{ID: chatID, UserID: userID, Name: "Original"}

	store := &fakeStore{
		getChatFn: func(ctx context.Context, uid, id uuid.UUID) (*models.Chat, error) {
			return existing, nil
		},
		updateChatFn: func(ctx context.Context, uid uuid.UUID, chat models.Chat) (*models.Chat, error) {
			t.Fatal("update should not be called for invalid tags")
			return nil, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String(), strings.NewReader(`{"tags":["1","2","3","4","5","6","7","8","9","10","11"]}`))
	req = mux.SetURLVars(req, map[string]string{"id": chatID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
}

func TestPatchChat_FavoriteLimitExceededReturnsBadRequest(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	chatID := uuid.New()
	existing := &models.Chat{ID: chatID, UserID: userID, Name: "Original"}

	store := &fakeStore{
		getChatFn: func(ctx context.Context, uid, id uuid.UUID) (*models.Chat, error) {
			return existing, nil
		},
		updateChatFn: func(ctx context.Context, uid uuid.UUID, chat models.Chat) (*models.Chat, error) {
			return nil, datastore.ErrFavoriteLimitExceeded
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String(), strings.NewReader(`{"is_favorite":true}`))
	req = mux.SetURLVars(req, map[string]string{"id": chatID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d: %s", http.StatusBadRequest, w.Code, w.Body.String())
	}
}

func TestPatchChatContext_ValidationAndNotFound(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	chatID := uuid.New()

	store := &fakeStore{
		getChatFn: func(ctx context.Context, uid, id uuid.UUID) (*models.Chat, error) {
			return nil, datastore.ErrChatNotFound
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	invalidReq := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String()+"/context", strings.NewReader(`{}`))
	invalidReq = mux.SetURLVars(invalidReq, map[string]string{"id": chatID.String()})
	invalidReq = invalidReq.WithContext(context.WithValue(invalidReq.Context(), middleware.UserIDKey, userID))
	invalidResp := httptest.NewRecorder()
	router.ServeHTTP(invalidResp, invalidReq)
	if invalidResp.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d for invalid request, got %d", http.StatusBadRequest, invalidResp.Code)
	}

	notFoundReq := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String()+"/context", strings.NewReader(`{"active_scratchpad":"x"}`))
	notFoundReq = mux.SetURLVars(notFoundReq, map[string]string{"id": chatID.String()})
	notFoundReq = notFoundReq.WithContext(context.WithValue(notFoundReq.Context(), middleware.UserIDKey, userID))
	notFoundResp := httptest.NewRecorder()
	router.ServeHTTP(notFoundResp, notFoundReq)
	if notFoundResp.Code != http.StatusNotFound {
		t.Fatalf("expected status %d for missing chat, got %d", http.StatusNotFound, notFoundResp.Code)
	}
}

func TestPatchChatContext_Unauthorized(t *testing.T) {
	t.Parallel()

	store := &fakeStore{}
	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	chatID := uuid.New()
	req := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String()+"/context", strings.NewReader(`{"active_scratchpad":"x"}`))
	req = mux.SetURLVars(req, map[string]string{"id": chatID.String()})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, w.Code)
	}
}

func TestPatchChatContext_MissingActivePersonality(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	chatID := uuid.New()

	store := &fakeStore{
		getChatFn: func(ctx context.Context, uid, id uuid.UUID) (*models.Chat, error) {
			return &models.Chat{ID: chatID, UserID: userID, PersonalityID: uuid.Nil}, nil
		},
	}

	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String()+"/context", strings.NewReader(`{"active_scratchpad":"x"}`))
	req = mux.SetURLVars(req, map[string]string{"id": chatID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d", http.StatusNotFound, w.Code)
	}
}
