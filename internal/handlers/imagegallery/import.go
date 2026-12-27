package imagegallery

import (
	"net/http"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/filechange"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
)

// ImportImage uploads a user image into the gallery without pinning it to a
// personality. Optional title/description metadata is persisted on the
// attachment record.
func (h *Handler) ImportImage(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	if h.agent == nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Image import is unavailable", nil)
		return
	}

	fileAttachment, tempFilePath, err := handlerutils.UploadFileAttachment(w, r, h.logger, userID)
	if err != nil {
		return
	}
	originalName := fileAttachment.Name
	fileAttachment.Name = normalizeImportedName(originalName, strings.TrimSpace(r.FormValue("title")))
	if description := strings.TrimSpace(r.FormValue("description")); description != "" {
		fileAttachment.Description = &description
	}

	if rawFolder := r.FormValue("folder"); strings.TrimSpace(rawFolder) != "" {
		folder, folderErr := models.NormalizeFolder(rawFolder)
		if folderErr != nil {
			handlerutils.AbandonFileAttachmentUpload(r.Context(), fileAttachment, tempFilePath)
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, folderErrorMessage(folderErr), folderErr)
			return
		}
		if models.IsReservedFolder(folder) {
			handlerutils.AbandonFileAttachmentUpload(r.Context(), fileAttachment, tempFilePath)
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, reservedFolderMessage, nil)
			return
		}
		fileAttachment.Folder = folder
	}

	createdAttachment, err := handlerutils.StoreAttachment(r.Context(), h.logger, handlerutils.AttachmentStorage{
		Records:  h.ds,
		Files:    h.fileStore,
		Pipeline: h.agent.ChunkPipeline(),
	}, userID, fileAttachment, tempFilePath, func(id uuid.UUID) string {
		// Images live in the image store the gallery serves from; any other file goes under files/
		// (ADR 0x043 §3), where a save in the file workspace writes its later versions too.
		if strings.HasPrefix(fileAttachment.FileType, models.ImageMIMEPrefix) {
			return storage.FileKeyForImage(userID, id, fileAttachment.Name)
		}
		return storage.FileKeyForUserFile(userID, id, fileAttachment.Name)
	})
	if err != nil {
		handlerutils.RespondWithUploadError(w, h.logger, err)
		return
	}

	filechange.Notify(r.Context(), filechange.Event{Kind: filechange.KindCreate, UserID: userID, File: createdAttachment})

	handlerutils.RespondWithJSON(w, h.logger, http.StatusCreated, createdAttachment)
}

func normalizeImportedName(originalName, providedTitle string) string {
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
