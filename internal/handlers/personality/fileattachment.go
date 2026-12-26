package personality

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
)

func (h *Handler) CreateFileAttachment(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	vars := mux.Vars(r)
	idStr := vars["id"]

	id, err := uuid.Parse(idStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid personality ID", err)
		return
	}

	if id == uuid.Nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid personality ID", errors.New("personality ID is required"))
		return
	}

	fileAttachment, tempFilePath, err := handlerutils.UploadFileAttachment(w, r, h.logger, userID)
	if err != nil {
		return
	}
	originalName := fileAttachment.Name
	fileAttachment.Name = normalizeAttachmentName(originalName, strings.TrimSpace(r.FormValue("title")))
	if description := strings.TrimSpace(r.FormValue("description")); description != "" {
		fileAttachment.Description = &description
	}

	fileAttachment.PersonalityID = &id

	createdAttachment, err := handlerutils.StoreAttachment(r.Context(), h.logger, handlerutils.AttachmentStorage{
		Records:  h.ds,
		Files:    h.agent.FileStore(),
		Pipeline: h.agent.ChunkPipeline(),
	}, userID, fileAttachment, tempFilePath, func(attachmentID uuid.UUID) string {
		return storage.FileKeyForPersonality(userID, id, attachmentID, fileAttachment.Name)
	})
	if err != nil {
		if errors.Is(err, datastore.ErrPersonalityNotFound) {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Personality not found", err)
			return
		}
		handlerutils.RespondWithUploadError(w, h.logger, err)
		return
	}

	handlerutils.RespondWithJSON(w, h.logger, http.StatusCreated, createdAttachment)
}

func normalizeAttachmentName(originalName, providedTitle string) string {
	if providedTitle == "" {
		return originalName
	}
	title := strings.TrimSpace(filepath.Base(providedTitle))
	if title == "" {
		return originalName
	}
	originalExt := filepath.Ext(originalName)
	if filepath.Ext(title) == "" && originalExt != "" {
		return title + originalExt
	}
	return title
}
