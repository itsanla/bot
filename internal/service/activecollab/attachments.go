package activecollab

import (
	"context"
	"fmt"
	"html"
	"log"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/itsanla/bot/internal/telegram"
)

// Telegram bots can upload documents up to 50 MB and photos up to 10 MB. A caption is
// limited to 1024 characters, an album to 10 files.
const (
	maxUploadBytes = 50 << 20
	maxPhotoBytes  = 10 << 20
	maxCaptionLen  = 1024
	maxAlbumSize   = 10
)

var (
	photoTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/webp": true}
	htmlTag    = regexp.MustCompile(`<[^>]*>`)
)

// attachmentsOf returns the files a notification should forward: the comment's files for a
// new comment, and the task's own files when the task is created or handed over.
func attachmentsOf(n Notification, related RelatedEntities) []Attachment {
	switch n.Class {
	case "NewCommentNotification":
		if c, ok := related.Comment[strconv.FormatInt(n.CommentID, 10)]; ok {
			return c.Attachments
		}
	case "NewTaskNotification", "TaskReassignedNotification":
		if n.ParentType == "Task" {
			if t, ok := related.Task[strconv.FormatInt(n.ParentID, 10)]; ok {
				return t.Attachments
			}
		}
	}
	return nil
}

// visibleLen counts what Telegram counts against the caption limit: the text without markup.
func visibleLen(htmlText string) int {
	return len([]rune(html.UnescapeString(htmlTag.ReplaceAllString(htmlText, ""))))
}

// deliver sends one notification as one Telegram message. Files ride along with the text as
// its caption (an album when there are several images); when the text is too long for a
// caption it goes first and the files follow as replies. A file that cannot be fetched
// never fails the notification: the text gets a link to it instead.
func (s *Service) deliver(ctx context.Context, n Notification, related RelatedEntities, projectID int64, text string) error {
	var pending []Attachment
	for _, a := range attachmentsOf(n, related) {
		if sent, err := s.db.IsAttachmentSent(a.ID); err == nil && !sent {
			pending = append(pending, a)
		}
	}

	files, failed := s.stage(ctx, pending)
	for _, a := range failed {
		text += fmt.Sprintf("\n\nLampiran tidak bisa diteruskan: <a href=\"%s\">%s</a>",
			s.baseURL+a.URLPath, html.EscapeString(a.Name))
	}

	threadID := s.threadFor(n, related)
	err := s.post(threadID, files, text)
	if err != nil && threadID != 0 && strings.Contains(err.Error(), "message thread not found") {
		log.Printf("[ActiveCollab] Topic %d for project #%d is gone, forgetting it", threadID, projectID)
		_ = s.db.DeleteProjectTopic(projectID)
		err = s.post(0, files, text)
	}
	if err != nil {
		return err
	}

	for _, a := range pending {
		_ = s.db.RecordAttachmentSent(a.ID)
	}
	return nil
}

// post sends the text with its files into one thread.
func (s *Service) post(threadID int64, files []telegram.MediaFile, text string) error {
	if len(files) == 0 {
		_, err := s.tg.SendMessageToThread(threadID, 0, text)
		return err
	}

	photos, docs := splitFiles(files)
	groups := chunk(photos)
	groups = append(groups, chunk(docs)...)

	caption := text
	var replyTo int64
	if visibleLen(text) > maxCaptionLen {
		id, err := s.tg.SendMessageToThread(threadID, 0, text)
		if err != nil {
			return err
		}
		caption, replyTo = "", id
	}

	for i, g := range groups {
		id, err := s.sendGroup(threadID, replyTo, g, caption)
		if err != nil {
			if strings.Contains(err.Error(), "message thread not found") {
				return err
			}
			log.Printf("[ActiveCollab] Files not sent: %v", err)
			if i == 0 && caption != "" {
				// The text carried by the first group would be lost with it.
				_, terr := s.tg.SendMessageToThread(threadID, 0, text)
				return terr
			}
			continue
		}
		if replyTo == 0 {
			replyTo = id
		}
		caption = ""
		time.Sleep(300 * time.Millisecond)
	}
	return nil
}

// sendGroup sends one batch of same-kind files. Photos Telegram refuses are retried as documents.
func (s *Service) sendGroup(threadID, replyTo int64, g []telegram.MediaFile, caption string) (int64, error) {
	send := func(files []telegram.MediaFile) (int64, error) {
		if len(files) == 1 {
			return s.tg.SendFile(threadID, replyTo, files[0], caption)
		}
		return s.tg.SendMediaGroup(threadID, replyTo, files, caption)
	}

	id, err := send(g)
	if err != nil && g[0].Photo && !strings.Contains(err.Error(), "message thread not found") {
		log.Printf("[ActiveCollab] Photo upload failed, retrying as documents: %v", err)
		docs := make([]telegram.MediaFile, len(g))
		for i, f := range g {
			f.Photo = false
			docs[i] = f
		}
		return send(docs)
	}
	return id, err
}

func splitFiles(files []telegram.MediaFile) (photos, docs []telegram.MediaFile) {
	for _, f := range files {
		if f.Photo {
			photos = append(photos, f)
		} else {
			docs = append(docs, f)
		}
	}
	return photos, docs
}

func chunk(files []telegram.MediaFile) [][]telegram.MediaFile {
	var out [][]telegram.MediaFile
	for len(files) > 0 {
		n := maxAlbumSize
		if len(files) < n {
			n = len(files)
		}
		out = append(out, files[:n])
		files = files[n:]
	}
	return out
}

// stage downloads the files. The second result lists those that could not be fetched or are
// over Telegram's upload limit.
func (s *Service) stage(ctx context.Context, atts []Attachment) ([]telegram.MediaFile, []Attachment) {
	var files []telegram.MediaFile
	var failed []Attachment
	for _, a := range atts {
		if a.Size > maxUploadBytes {
			log.Printf("[ActiveCollab] Attachment %d (%s) is %d bytes, over the upload limit", a.ID, a.Name, a.Size)
			failed = append(failed, a)
			continue
		}
		data, ok, err := s.client.DownloadAttachment(ctx, a.ID, maxUploadBytes)
		if err != nil || !ok {
			log.Printf("[ActiveCollab] Attachment %d (%s) not fetched: %v", a.ID, a.Name, err)
			failed = append(failed, a)
			continue
		}
		name := strings.TrimSpace(a.Name)
		if name == "" {
			name = fmt.Sprintf("attachment-%d", a.ID)
		}
		files = append(files, telegram.MediaFile{
			Name:  name,
			Data:  data,
			Photo: photoTypes[a.MimeType] && len(data) <= maxPhotoBytes,
		})
	}
	return files, failed
}
