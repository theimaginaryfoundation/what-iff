package storage

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func TestAttachmentObjectKeys(t *testing.T) {
	userID, id, chatID := uuid.New(), uuid.New(), uuid.New()
	obj := AttachmentObject{UserID: userID, ID: id, Name: "a.png", FileType: "image/png", ChatID: &chatID}
	derived := FileKeyForAttachment(userID, id, "a.png", "image/png", &chatID, nil)

	assert.Equal(t, []string{derived}, obj.Keys(), "no recorded key: only the derived one")

	obj.S3Key = "  custom/key.png  "
	assert.Equal(t, []string{"custom/key.png", derived}, obj.Keys(), "the recorded key first, then the derived one")

	obj.S3Key = derived
	assert.Equal(t, []string{derived}, obj.Keys(), "the derived key isn't tried twice")
}
