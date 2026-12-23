package relaykit

import (
	"context"
	"fmt"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// minAnswerToNotesRatio is how long a reply's final answer must be, as a share of the notes
// before it, to stand in for them. It matches the app's fold (narration.helpers.ts).
const minAnswerToNotesRatio = 0.25

// ReplyText is the text of a reply to post: all of it, except narration the app folds away as
// progress notes. The OpenAI models label what they write before a tool call commentary, and
// then write an answer that stands alone and often restates it, so posting both reads as the
// same reply twice. The rule is the app's (foldedNarrationIndex in narration.helpers.ts): text
// the vendor did not label, and notes the answer is too short to restate, are posted whole. Lengths
// are counted as the app counts them, in UTF-16 units.
func ReplyText(reply *models.ChatMessage) string {
	text, at := reply.Message, reply.FinalRoundOffset
	if !reply.PreambleCommentary || at <= 0 || at >= len(text) {
		return text
	}
	notes, answer := strings.TrimSpace(text[:at]), strings.TrimSpace(text[at:])
	if notes == "" || answer == "" ||
		float64(models.UTF16CodeUnitCount(answer)) < minAnswerToNotesRatio*float64(models.UTF16CodeUnitCount(notes)) {
		return text
	}
	return answer
}

// FileReader reads stored attachment bytes (the object store satisfies it). DownloadFile
// returns (nil, nil) when the key does not exist.
type FileReader interface {
	DownloadFile(ctx context.Context, key string) ([]byte, error)
}

// ReplyFile is a reply attachment loaded for posting.
type ReplyFile struct {
	Name        string
	ContentType string
	Data        []byte
}

// LoadReplyFiles reads the files saved with a reply (generated images, say) for posting,
// within a platform's limits: at most maxFiles, maxBytes in all. Files left out, whether too
// many, too large or unreadable, are returned by name so the post can say so instead of
// dropping them silently. Existing files the agent only fetched to look at (ContextOnly) are
// not the reply's output and are neither posted nor mentioned.
func LoadReplyFiles(ctx context.Context, files FileReader, reply *models.ChatMessage, maxFiles, maxBytes int, logger *zap.Logger) (out []ReplyFile, skipped []string) {
	if files == nil || reply == nil {
		return nil, nil
	}
	total := 0
	for _, att := range reply.Attachments {
		if att == nil || att.S3Key == "" || att.ContextOnly {
			continue
		}
		if len(out) >= maxFiles {
			skipped = append(skipped, att.Name)
			continue
		}
		data, err := files.DownloadFile(ctx, att.S3Key)
		if err != nil || len(data) == 0 {
			if err != nil && logger != nil {
				logger.Warn("relay: read reply attachment", zap.String("attachment_id", att.ID.String()), zap.Error(err))
			}
			skipped = append(skipped, att.Name)
			continue
		}
		if total+len(data) > maxBytes {
			skipped = append(skipped, att.Name)
			continue
		}
		total += len(data)
		out = append(out, ReplyFile{Name: att.Name, ContentType: att.FileType, Data: data})
	}
	return out, skipped
}

// SkippedNote names the reply's files that could not be posted to platform ("Discord"),
// for the note added to the posted text.
func SkippedNote(platform string, names []string) string {
	return fmt.Sprintf("Couldn't attach to %s (too large, too many, or unavailable): %s", platform, strings.Join(names, ", "))
}
