package provider

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3/responses"
	"github.com/theimaginaryfoundation/what-iff/internal/imageutil"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"go.uber.org/zap"
)

// Regex to match sentences containing sandbox:/mnt/data/* links
// This matches markdown links like [text](sandbox:/mnt/data/file.ext) within sentences
var sandboxLinkRegex = regexp.MustCompile(`\[[^\]]*\]\(sandbox:/mnt/data/[^)]+\)`)

// Split text into sentences by looking for sentence-ending punctuation followed by whitespace or end of string
var sentenceRegex = regexp.MustCompile(`([.!?]+)\s+`)

// inlineSpacesRegex matches a run of spaces or tabs inside a line, not its indentation.
var inlineSpacesRegex = regexp.MustCompile(`(\S)[ \t]{2,}`)

// SaveMessageAttachments stores the images OpenAI's own image tool made for a reply, and returns how
// many could not be stored, so the reply can say so.
func (a *OpenAIProvider) SaveMessageAttachments(ctx context.Context, userID, chatMessageID uuid.UUID, resp *responses.Response) (unsaved int) {
	for _, output := range resp.Output {
		switch output.Type {
		case "image_generation_call":
			if err := a.saveImageAttachment(ctx, userID, chatMessageID, output.AsImageGenerationCall()); err != nil {
				a.zapLog().Error("failed to save generated image",
					zap.String("chat_message_id", chatMessageID.String()),
					zap.Error(err))
				unsaved++
			}
		}
	}
	return unsaved
}

// saveImageAttachment stores one image as an attachment of the reply, or leaves nothing behind.
func (a *OpenAIProvider) saveImageAttachment(ctx context.Context, userID, chatMessageID uuid.UUID, image responses.ResponseOutputItemImageGenerationCall) error {
	a.zapLog().Info("image generation call response", zap.Any("extra_fields", image.JSON.ExtraFields))

	rawBytes, err := base64.StdEncoding.DecodeString(image.Result)
	if err != nil {
		return fmt.Errorf("decode image result: %w", err)
	}
	if len(rawBytes) == 0 {
		return errors.New("image result is empty")
	}
	if a.fileStore == nil {
		return errors.New("no file store is configured")
	}

	imageName := fmt.Sprintf("image_%s.png", image.ID)
	created, err := a.ds.CreateFileAttachment(ctx, userID, models.FileAttachment{
		UserID:        userID,
		Name:          imageName,
		FileType:      "image/png",
		ChatMessageID: &chatMessageID,
	})
	if err != nil {
		return fmt.Errorf("create file attachment: %w", err)
	}

	// Stored compact, like every generated image (ADR 0x047 §9).
	rawBytes = imageutil.CompactPNGForStorage(rawBytes)
	imgKey := storage.FileKeyForImage(userID, created.ID, imageName)
	if err := storage.SaveAttachmentObject(ctx, a.zapLog(), a.fileStore, a.ds, userID, created.ID, imgKey, func() error {
		return a.fileStore.UploadFile(ctx, imgKey, rawBytes, "image/png")
	}); err != nil {
		return err
	}
	imageutil.UploadThumbnail(ctx, a.fileStore, a.zapLog(), userID, created.ID, rawBytes, nil)
	return nil
}

// StripOpenAIFileLinks removes sentences containing OpenAI sandbox file download links
// from the provided text. This prevents users from seeing broken sandbox:/mnt/data/* links
// since we create our own FileAttachments for user access.
// Text without such a link is returned unchanged; otherwise newlines, indentation and markdown
// formatting are kept.
func StripOpenAIFileLinks(text string) string {
	if !sandboxLinkRegex.MatchString(text) {
		return text
	}

	// Find all sentence boundaries
	matches := sentenceRegex.FindAllStringIndex(text, -1)

	if len(matches) == 0 {
		// No sentence separators found: the entire text is the sentence with the link.
		return ""
	}

	var result strings.Builder
	lastEnd := 0

	for _, match := range matches {
		// Extract sentence with its surrounding context (preserve original spacing)
		sentenceStart := lastEnd
		sentenceEnd := match[0]
		puncEnd := match[1]

		// Get the sentence content (before punctuation)
		sentenceContent := text[sentenceStart:sentenceEnd]

		// Check if this sentence contains a sandbox link
		if !sandboxLinkRegex.MatchString(sentenceContent) {
			// Keep the sentence with its original spacing and punctuation
			result.WriteString(text[sentenceStart:puncEnd])
		}

		lastEnd = puncEnd
	}

	// Handle the last sentence (after the last punctuation)
	if lastEnd < len(text) {
		lastSentence := text[lastEnd:]
		if !sandboxLinkRegex.MatchString(lastSentence) {
			result.WriteString(lastSentence)
		}
	}

	// Removing a sentence can leave the spaces from both sides of it.
	return strings.TrimSpace(inlineSpacesRegex.ReplaceAllString(result.String(), "$1 "))
}
