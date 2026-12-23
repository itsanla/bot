package dwm

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log"
	"strings"
	"time"

	"github.com/itsanla/bot/internal/telegram"
)

const updatesOffsetKey = "dwm_updates"

// Listen reads replies from the private chat until ctx ends. Updates that arrived while the
// bot was not running are skipped the first time, so old messages never trigger a submit.
func (s *Service) Listen(ctx context.Context) {
	offset, err := s.db.GetLastEventID(updatesOffsetKey)
	if err != nil {
		log.Printf("[dwm] cannot read updates offset: %v", err)
		return
	}
	if offset == 0 {
		offset = s.skipPending()
	}
	log.Printf("[dwm] listening for replies in chat %d", s.cfg.ChatID)

	for ctx.Err() == nil {
		updates, err := s.tg.GetUpdates(offset, 30)
		if err != nil {
			log.Printf("[dwm] getUpdates failed: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
			continue
		}
		for _, u := range updates {
			offset = u.UpdateID + 1
			if u.Message != nil {
				s.handle(ctx, u.Message)
			}
			if err := s.db.SetLastEventID(updatesOffsetKey, offset); err != nil {
				log.Printf("[dwm] cannot store updates offset: %v", err)
			}
		}
	}
}

func (s *Service) skipPending() int64 {
	updates, err := s.tg.GetUpdates(0, 0)
	if err != nil || len(updates) == 0 {
		return 0
	}
	next := updates[len(updates)-1].UpdateID + 1
	_ = s.db.SetLastEventID(updatesOffsetKey, next)
	log.Printf("[dwm] skipped %d pending updates", len(updates))
	return next
}

func (s *Service) reply(to int64, text string) {
	if _, err := s.tg.SendMessageToThread(0, to, text); err != nil {
		log.Printf("[dwm] reply failed: %v", err)
	}
}

// replyTask replies about one task and links the reply to it, so answering the reply
// (for example to fix a rejected submit) is matched to the same task.
func (s *Service) replyTask(to int64, taskID, text string) {
	id, err := s.tg.SendMessageToThread(0, to, text)
	if err != nil {
		log.Printf("[dwm] reply failed: %v", err)
		return
	}
	_ = s.db.RecordDwmMessage(id, taskID)
}

func (s *Service) handle(ctx context.Context, m *telegram.Message) {
	if m.Chat.ID != s.cfg.ChatID || m.From == nil || m.From.ID != s.cfg.ChatID {
		return
	}
	text := strings.TrimSpace(m.Text)
	if text == "" {
		return
	}

	if m.ReplyToMessage == nil {
		if strings.HasPrefix(text, "+") {
			s.reply(m.MessageID, "Balas (reply) pesan pengumuman DWM, bukan pesan baru.")
		}
		return
	}
	taskID, ok, err := s.db.DwmTaskIDByMessage(m.ReplyToMessage.MessageID)
	if err != nil {
		log.Printf("[dwm] lookup failed: %v", err)
		return
	}
	if !ok {
		return
	}
	rec, known, err := s.db.GetDwmTask(taskID)
	if err != nil || !known {
		return
	}
	if rec.Submitted {
		s.replyTask(m.MessageID, taskID, "Task ini sudah dikirim.")
		return
	}

	if _, err := s.cam.GetTask(ctx, taskID); errors.Is(err, errTaskGone) {
		_ = s.db.MarkDwmSubmitted(taskID)
		s.replyTask(m.MessageID, taskID, "Task ini sudah tidak terbuka (mungkin sudah dikirim dari AlurKerja).")
		return
	} else if err != nil {
		s.replyTask(m.MessageID, taskID, "<b>Gagal membaca task.</b>\n"+html.EscapeString(err.Error())+"\nTask masih terbuka. Balas lagi pesan pengumuman untuk mengirim ulang.")
		return
	}

	vars, problems, summary, err := s.build(ctx, rec.Kind, taskID, text)
	if err != nil {
		s.replyTask(m.MessageID, taskID, "<b>Gagal menyiapkan data.</b>\n"+html.EscapeString(err.Error())+"\nTask masih terbuka. Balas lagi pesan pengumuman untuk mengirim ulang.")
		return
	}
	if len(problems) > 0 {
		s.replyTask(m.MessageID, taskID, "<b>Belum dikirim.</b>\n"+html.EscapeString(strings.Join(problems, "\n"))+"\nBalas lagi pesan pengumuman dengan isi yang diperbaiki.")
		return
	}

	if err := s.cam.Complete(ctx, taskID, vars); err != nil {
		if errors.Is(err, errTaskGone) {
			_ = s.db.MarkDwmSubmitted(taskID)
			s.replyTask(m.MessageID, taskID, "Task ini sudah tidak terbuka (mungkin sudah dikirim dari AlurKerja).")
			return
		}
		log.Printf("[dwm] complete task %s failed: %v", taskID, err)
		s.replyTask(m.MessageID, taskID, "<b>Gagal mengirim ke AlurKerja.</b>\n"+html.EscapeString(err.Error())+"\nTask masih terbuka. Balas lagi pesan pengumuman untuk mengirim ulang.")
		return
	}
	_ = s.db.MarkDwmSubmitted(taskID)
	log.Printf("[dwm] submitted %s task %s", rec.Kind, taskID)
	s.replyTask(m.MessageID, taskID, "<b>Terkirim: "+titleOf(rec.Kind)+"</b>\n"+summary)
}

// build turns a reply into the variables of the task, a list of problems that block the
// submit, and a summary for the confirmation message.
func (s *Service) build(ctx context.Context, kind, taskID, text string) (map[string]string, []string, string, error) {
	if kind == kindPlan {
		tv, err := s.cam.Variables(ctx, taskID)
		if err != nil {
			return nil, nil, "", err
		}
		items, problems := parsePlan(text, draftOf(tv["daily_plan"].text()))
		if len(problems) > 0 {
			return nil, problems, "", nil
		}
		vars, err := planVariables(items)
		if err != nil {
			return nil, nil, "", err
		}
		var b strings.Builder
		for i, it := range items {
			fmt.Fprintf(&b, "%d. %s\n", i+1, html.EscapeString(it))
		}
		return vars, nil, strings.TrimRight(b.String(), "\n"), nil
	}

	tv, err := s.cam.Variables(ctx, taskID)
	if err != nil {
		return nil, nil, "", err
	}
	planned := plannedOf(tv["daily_plan"].text())
	in, problems := parseReport(text, planned, tv["has_overdue_today"].text() == "true")
	if len(problems) > 0 {
		return nil, problems, "", nil
	}
	vars, err := in.variables()
	if err != nil {
		return nil, nil, "", err
	}

	var b strings.Builder
	for i, p := range in.Planned {
		fmt.Fprintf(&b, "%d. %s: %s", i+1, html.EscapeString(p.Aktivitas), strings.ToLower(p.Status))
		if p.Catatan != "" {
			fmt.Fprintf(&b, " (%s)", html.EscapeString(p.Catatan))
		}
		b.WriteString("\n")
	}
	for _, e := range in.Extra {
		fmt.Fprintf(&b, "+ %s\n", html.EscapeString(e))
	}
	fmt.Fprintf(&b, "Mood: %s\nBesok: %d rencana", in.Mood, len(in.Tomorrow))
	return vars, nil, b.String(), nil
}
