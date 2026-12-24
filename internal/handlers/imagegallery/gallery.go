package imagegallery

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/imageutil"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.uber.org/zap"
)

// ListImages returns a paginated list of the authenticated user's gallery files. kind picks images
// (the default), every other file ("files") or both ("all"). file_content is deliberately excluded
// from the list response; clients fetch image bytes via GetImageContent and other files' bytes via
// GET /file-attachment/{id}.
func (h *Handler) ListImages(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	page := handlerutils.PageParam(r.URL.Query().Get("page"))
	limit := handlerutils.PageSizeParam(r.URL.Query().Get("limit"), 20, handlerutils.MaxPageSize)

	kind, err := models.ParseGalleryKind(r.URL.Query().Get("kind"))
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, err.Error(), err)
		return
	}
	// Reference copies (one per chat reuse of a gallery image) are excluded in SQL
	// so each stored image is listed once via its original row. Listing the copy
	// instead made an image's Generated/Imported class flip after reuse, and
	// per-page dedupe below cannot see duplicates split across pages.
	filters := models.FileAttachmentFilters{Kind: kind, ExcludeReferenceCopies: true}

	// Optional filename search. Trimmed to avoid whitespace-only filters silently
	// returning the full library. Used both by the gallery view's search box and by
	// the cross-resource /search endpoint when it composes against this handler.
	if name := strings.TrimSpace(r.URL.Query().Get("name")); name != "" {
		filters.Name = &name
	}
	// folder narrows to one folder's own images ("" is the top level); leave it out to list
	// every image, as before. It is a presence check, not a value check, because the top level
	// is the empty path.
	if raw, present := r.URL.Query()["folder"]; present && len(raw) > 0 {
		folder, folderErr := models.NormalizeFolder(raw[0])
		if folderErr != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, folderErrorMessage(folderErr), folderErr)
			return
		}
		filters.Folder = &folder
	}
	if personalityIDRaw := strings.TrimSpace(r.URL.Query().Get("personality_id")); personalityIDRaw != "" {
		personalityID, parseErr := uuid.Parse(personalityIDRaw)
		if parseErr != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid personality_id", parseErr)
			return
		}
		filters.PersonalityID = &personalityID
	}
	if globalOnlyRaw := strings.TrimSpace(r.URL.Query().Get("global_only")); globalOnlyRaw != "" {
		globalOnly, parseErr := strconv.ParseBool(globalOnlyRaw)
		if parseErr != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid global_only flag", parseErr)
			return
		}
		filters.GlobalOnly = &globalOnly
		if globalOnly {
			filters.PersonalityID = nil
		}
	}

	result, err := h.ds.ListFileAttachments(r.Context(), userID, page, limit, filters)
	if err != nil {
		h.logger.Error("image gallery: failed to list images",
			zap.String("user_id", userID.String()),
			zap.Error(err))
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to list images", err)
		return
	}

	// Gallery rows can include lightweight reference attachments created for chat
	// reuse. Dedupe by underlying object identity so UI shows a single asset card.
	result.Results = dedupeGalleryImages(result.Results)
	// Keep TotalCount from ListFileAttachments (pre-page DB count). Replacing it with
	// len(deduped page) broke pagination so older pages were unreachable.

	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, result)
}

func dedupeGalleryImages(rows []any) []any {
	if len(rows) <= 1 {
		return rows
	}
	seen := make(map[string]struct{}, len(rows))
	out := make([]any, 0, len(rows))
	for _, row := range rows {
		att, ok := row.(*models.FileAttachment)
		if !ok || att == nil {
			out = append(out, row)
			continue
		}

		key := strings.TrimSpace(att.S3Key)
		if key == "" && att.FileID != nil {
			key = "file_id:" + strings.TrimSpace(*att.FileID)
		}
		if key == "" {
			// Keep records with no shared identity key.
			out = append(out, row)
			continue
		}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, row)
	}
	return out
}

// GetFileInfo returns one gallery file's metadata (any kind), the same shape the list returns, so
// a link to a file opens its viewer even when the file is not on a page the client has loaded.
func (h *Handler) GetFileInfo(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	id, err := uuid.Parse(mux.Vars(r)["id"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid file ID", err)
		return
	}

	attachment, err := h.ds.GetFileAttachment(r.Context(), userID, id)
	if err != nil {
		if errors.Is(err, datastore.ErrFileAttachmentNotFound) {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "File not found", nil)
		} else {
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to fetch file", err)
		}
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, attachment)
}

// GetImageContent proxies image bytes for a single attachment. Query param:
//
//	?size=thumbnail  — returns the JPEG thumbnail (default)
//	?size=full       — returns the full-resolution image
//
// Resolution order: canonical and derived S3/local object keys.
func (h *Handler) GetImageContent(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	idStr := mux.Vars(r)["id"]
	id, err := uuid.Parse(idStr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid image ID", err)
		return
	}

	attachment, err := h.ds.GetFileAttachment(r.Context(), userID, id)
	if err != nil {
		if errors.Is(err, datastore.ErrFileAttachmentNotFound) {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Image not found", nil)
		} else {
			h.logger.Error("image gallery: failed to fetch attachment",
				zap.String("id", idStr),
				zap.Error(err))
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to fetch image", err)
		}
		return
	}

	if !strings.HasPrefix(attachment.FileType, models.ImageMIMEPrefix) {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Not an image attachment", nil)
		return
	}

	// A save replaces an image's bytes under the same URL, so a cached copy must be revalidated
	// (ADR 0x043 §3); content_version says whether it still holds.
	etag := strconv.Quote(strconv.Itoa(attachment.ContentVersion))
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	size := r.URL.Query().Get("size")
	wantThumb := size != "full"

	data, contentType, source := storage.ResolveAttachmentImage(r.Context(), h.logger, h.fileStore, userID, attachment, wantThumb)
	if len(data) == 0 {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Image data not available", nil)
		return
	}

	if wantThumb && source != telemetry.ImageSourceThumbnail {
		// Served the full image for want of a thumbnail; write one so the next read is small.
		imageutil.BackfillThumbnail(h.fileStore, h.logger, userID, attachment.ID, data)
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	handlerutils.AllowSlowDownload(w, h.logger, int64(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
