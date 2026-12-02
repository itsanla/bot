package activecollab

import (
	"context"
	"fmt"
	"html"
	"log"
	"strconv"
	"strings"
	"time"
)

// Telegram bots can upload documents up to 50 MB and photos up to 10 MB.
const (
	maxUploadBytes = 50 << 20
	maxPhotoBytes  = 10 << 20
)

var photoTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/webp": true}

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

// forwardAttachments posts the notification's files into the topic as replies to the text
// message. A file that cannot be forwarded never fails the notification: the text is
// already delivered, so the reader gets a link to the file instead.
func (s *Service) forwardAttachments(ctx context.Context, n Notification, related RelatedEntities, threadID, replyTo int64) {
	for _, a := range attachmentsOf(n, related) {
		select {
		case <-ctx.Done():
			return
		default:
		}

		if sent, err := s.db.IsAttachmentSent(a.ID); err != nil || sent {
			continue
		}

		if err := s.forwardAttachment(ctx, a, threadID, replyTo); err != nil {
			log.Printf("[ActiveCollab] Attachment %d (%s) not forwarded: %v", a.ID, a.Name, err)
			link := s.baseURL + a.URLPath
			_, _ = s.tg.SendMessageToThread(threadID, replyTo, fmt.Sprintf(
				"Lampiran tidak bisa diteruskan: <a href=\"%s\">%s</a>", link, html.EscapeString(a.Name)))
		}
		_ = s.db.RecordAttachmentSent(a.ID)
		time.Sleep(300 * time.Millisecond)
	}
}

func (s *Service) forwardAttachment(ctx context.Context, a Attachment, threadID, replyTo int64) error {
	if a.Size > maxUploadBytes {
		return fmt.Errorf("file %d bytes exceeds the %d byte upload limit", a.Size, maxUploadBytes)
	}

	data, ok, err := s.client.DownloadAttachment(ctx, a.ID, maxUploadBytes)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("file exceeds the %d byte upload limit", maxUploadBytes)
	}

	name := strings.TrimSpace(a.Name)
	if name == "" {
		name = fmt.Sprintf("attachment-%d", a.ID)
	}
	caption := html.EscapeString(name)

	if photoTypes[a.MimeType] && len(data) <= maxPhotoBytes {
		if err := s.tg.SendFile(threadID, replyTo, name, data, caption, true); err == nil {
			return nil
		} else {
			log.Printf("[ActiveCollab] Photo upload of %s failed, retrying as document: %v", name, err)
		}
	}
	return s.tg.SendFile(threadID, replyTo, name, data, caption, false)
}
