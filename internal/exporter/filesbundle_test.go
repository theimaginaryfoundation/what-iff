package exporter

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestFileExportCategoryOf(t *testing.T) {
	chat, persona, skill := uuid.New(), uuid.New(), uuid.New()
	cases := []struct {
		name string
		f    models.FileAttachment
		want string
	}{
		{"skill file", models.FileAttachment{Origin: models.FileOriginSkill, SkillID: &skill, FileType: "text/markdown"}, FileCategorySkillFile},
		{"agent file", models.FileAttachment{Origin: models.FileOriginAgent, FileType: "image/png"}, FileCategoryAgentFile},
		{"generated image", models.FileAttachment{FileType: "image/png", Source: models.FileAttachmentSourceGenerated}, FileCategoryGeneratedImage},
		{"uploaded image", models.FileAttachment{FileType: "IMAGE/JPEG", ChatID: &chat, Source: models.FileAttachmentSourceImported}, FileCategoryUploadedImage},
		{"reply output", models.FileAttachment{FileType: "text/csv", ChatID: &chat, Source: models.FileAttachmentSourceGenerated}, FileCategoryChatOutput},
		{"chat upload", models.FileAttachment{FileType: "application/pdf", ChatID: &chat, Source: models.FileAttachmentSourceImported}, FileCategoryChatUpload},
		{"personality doc", models.FileAttachment{FileType: "application/pdf", PersonalityID: &persona}, FileCategoryPersonalityFile},
		{"gallery import", models.FileAttachment{FileType: "application/pdf"}, FileCategoryGalleryFile},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, FileExportCategoryOf(c.f))
		})
	}
}

func TestFileExportPath_StaysInsideTheArchive(t *testing.T) {
	id := uuid.MustParse("12345678-0000-0000-0000-000000000000")
	cases := []struct {
		name string
		f    models.FileAttachment
		want string
	}{
		{"plain", models.FileAttachment{ID: id, Name: "cat.png"}, "files/gallery/12345678_cat.png"},
		{"folder", models.FileAttachment{ID: id, Name: "q3.csv", Folder: "reports/2026"}, "files/gallery/reports/2026/12345678_q3.csv"},
		{"traversal", models.FileAttachment{ID: id, Name: "../../etc/passwd", Folder: "../../.."}, "files/gallery/12345678__.._etc_passwd"},
		{"windows", models.FileAttachment{ID: id, Name: `a:b*c?.txt`, Folder: `x\y`}, "files/gallery/x/y/12345678_a_b_c_.txt"},
		{"empty", models.FileAttachment{ID: id, Name: "  "}, "files/gallery/12345678_file"},
		{"control", models.FileAttachment{ID: id, Name: "bad\x00\nname.txt"}, "files/gallery/12345678_badname.txt"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := FileExportPath(c.f, FileCategoryGalleryFile)
			assert.Equal(t, c.want, got)
			for _, seg := range strings.Split(got, "/") {
				assert.NotEqual(t, "..", seg)
			}
		})
	}
	long := strings.Repeat("é", 200) + ".png"
	got := FileExportPath(models.FileAttachment{ID: id, Name: long}, FileCategoryGalleryFile)
	assert.True(t, strings.HasSuffix(got, ".png"))
	assert.LessOrEqual(t, len(got[strings.LastIndex(got, "/")+1:]), maxSegmentLen+9)
}

func TestShouldDeflate(t *testing.T) {
	assert.True(t, ShouldDeflate("text/plain; charset=utf-8", "a.txt"))
	assert.True(t, ShouldDeflate("application/json", "a.json"))
	assert.True(t, ShouldDeflate("image/svg+xml", "a.svg"))
	assert.True(t, ShouldDeflate("application/octet-stream", "notes.md"))
	assert.False(t, ShouldDeflate("image/png", "a.png"))
	assert.False(t, ShouldDeflate("video/mp4", "a.mp4"))
	assert.False(t, ShouldDeflate("application/zip", "a.zip"))
	assert.False(t, ShouldDeflate("application/pdf", "a.pdf"))
	assert.False(t, ShouldDeflate("", "blob.bin"))
}

func TestStorageAreaOf(t *testing.T) {
	p := "users/u1/"
	assert.Equal(t, "images", StorageAreaOf(p, "users/u1/images/abc_cat.png"))
	assert.Equal(t, StorageAreaThumbnails, StorageAreaOf(p, "users/u1/images/thumbs/abc.jpg"))
	assert.Equal(t, StorageAreaPreviews, StorageAreaOf(p, "users/u1/previews/h.png"))
	assert.Equal(t, StorageAreaSpeech, StorageAreaOf(p, "users/u1/speech/t/0001.mp3"))
	assert.Equal(t, "chats", StorageAreaOf(p, "users/u1/chats/c/f.txt"))
	assert.Equal(t, StorageAreaRoot, StorageAreaOf(p, "users/u1/abc_legacy.txt"))
	assert.Equal(t, StorageAreaOther, StorageAreaOf(p, "users/u1/mystery/x"))
	assert.Equal(t, StorageAreaOther, StorageAreaOf(p, "exports/u1/x.zip"))
}

func TestStorageTallySummary(t *testing.T) {
	tally := NewStorageTally()
	tally.AddStored("images", 10)
	tally.AddStored("images", 20)
	tally.AddExported("images", 10)
	tally.AddStored(StorageAreaThumbnails, 5)
	got := tally.Summary(true)
	assert.Len(t, got, 2)
	assert.Equal(t, "images", got[0].Area)
	assert.True(t, got[0].Included)
	assert.NotEmpty(t, got[0].Note, "an unreferenced object is explained")
	assert.False(t, got[1].Included)
	assert.Empty(t, NewStorageTally().Summary(false))
}
