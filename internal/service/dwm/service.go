// Package dwm announces the Daily Work Monitoring tasks of AlurKerja (Plan and Report Today's
// Activities) in a private Telegram chat and submits them from the reply: every line that
// starts with + is one point.
package dwm

import (
	"context"
	"fmt"
	"html"
	"log"
	"strings"
	"time"

	"github.com/itsanla/bot/internal/db"
	"github.com/itsanla/bot/internal/telegram"
)

const (
	keyPlan   = "Activity_1nb03b2"
	keyReport = "Activity_16k4vku"

	kindPlan   = "plan"
	kindReport = "report"
)

type Config struct {
	Email       string
	ProcessKey  string
	TenantID    string
	ChatID      int64
	StartHour   int
	EndHour     int
	Interval    time.Duration
	RemindEvery time.Duration
	Timezone    string
}

type Service struct {
	cfg Config
	cam *camundaClient
	db  *db.DB
	tg  *telegram.Client
	loc *time.Location
}

func NewService(cfg Config, camundaURL, camundaUser, camundaPassword string, database *db.DB, tg *telegram.Client) *Service {
	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		loc = time.FixedZone("WIB", 7*3600)
	}
	return &Service{
		cfg: cfg,
		cam: newCamundaClient(camundaURL, camundaUser, camundaPassword),
		db:  database,
		tg:  tg,
		loc: loc,
	}
}

func (s *Service) Name() string            { return "dwm" }
func (s *Service) Interval() time.Duration { return s.cfg.Interval }

func kindOf(key string) string {
	switch key {
	case keyPlan:
		return kindPlan
	case keyReport:
		return kindReport
	}
	return ""
}

// Run looks for open Plan and Report tasks of the configured user on working days and
// announces each one once; unsubmitted tasks are reminded at RemindEvery.
func (s *Service) Run(ctx context.Context) error {
	now := time.Now().In(s.loc)
	if wd := now.Weekday(); wd == time.Saturday || wd == time.Sunday {
		return nil
	}
	if now.Hour() < s.cfg.StartHour || now.Hour() >= s.cfg.EndHour {
		return nil
	}

	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, s.loc)
	tasks, err := s.cam.OpenTasks(ctx, s.cfg.Email, s.cfg.ProcessKey, s.cfg.TenantID, dayStart)
	if err != nil {
		return err
	}

	for _, t := range tasks {
		kind := kindOf(t.TaskDefinitionKey)
		if kind == "" {
			continue
		}
		rec, known, err := s.db.GetDwmTask(t.ID)
		if err != nil {
			return err
		}
		if !known {
			if err := s.announce(ctx, t, kind); err != nil {
				log.Printf("[dwm] announce task %s failed: %v", t.ID, err)
			}
			continue
		}
		if rec.Submitted || s.cfg.RemindEvery <= 0 || time.Since(rec.LastRemindAt) < s.cfg.RemindEvery {
			continue
		}
		text := fmt.Sprintf("<b>Belum diisi: %s</b>\nBalas pesan pengumuman di atas dengan baris berawalan +.", titleOf(kind))
		id, err := s.tg.SendMessageToThread(0, rec.FirstMessageID, text)
		if err != nil {
			log.Printf("[dwm] reminder for task %s failed: %v", t.ID, err)
			continue
		}
		_ = s.db.RecordDwmMessage(id, t.ID)
		_ = s.db.TouchDwmRemind(t.ID)
	}
	return nil
}

func titleOf(kind string) string {
	if kind == kindPlan {
		return "Plan Today's Activities"
	}
	return "Report Today's Activities"
}

func (s *Service) announce(ctx context.Context, t camundaTask, kind string) error {
	vars, err := s.cam.Variables(ctx, t.ID)
	if err != nil {
		return err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "<b>DWM: %s</b>\n", titleOf(kind))
	timer, label := "morning_timer", "Batas"
	if kind == kindReport {
		timer = "late_timer"
	}
	if v, ok := vars[timer]; ok {
		if at, err := time.Parse(time.RFC3339, v.text()); err == nil {
			fmt.Fprintf(&b, "%s %s WIB\n", label, at.In(s.loc).Format("15:04"))
		}
	}

	if kind == kindPlan {
		draft := draftOf(vars["daily_plan"].text())
		if len(draft) > 0 {
			b.WriteString("\nRencana dari laporan kemarin:\n")
			for i, d := range draft {
				fmt.Fprintf(&b, "%d. %s\n", i+1, html.EscapeString(d))
			}
			b.WriteString("\nBalas pesan ini. Tulis <code>ok</code> untuk memakai rencana itu. Untuk menambah, tulis <code>ok</code> lalu baris + dan -. Tanpa <code>ok</code>, balasan menggantikan seluruh rencana.\n")
			b.WriteString("<pre>ok\n+ kategori\n- poin tambahan</pre>")
		} else {
			b.WriteString("\nBalas pesan ini. + untuk kategori, - untuk tiap poin:\n<pre>+ kategori\n- poin 1\n- poin 2\n\n+ kategori 2\n- poin 1</pre>")
		}
	} else {
		planned := plannedOf(vars["daily_plan"].text())
		if len(planned) > 0 {
			b.WriteString("\nRencana hari ini:\n")
			for i, p := range planned {
				fmt.Fprintf(&b, "%d. %s\n", i+1, html.EscapeString(p.Aktivitas))
			}
		}
		b.WriteString("\nBalas pesan ini. Semua rencana dianggap selesai. Yang wajib hanya bagian besok.\n")
		b.WriteString("<pre>+ kategori kegiatan lain hari ini\n- poin 1\n- poin 2\n\n")
		b.WriteString("2 sebagian: alasan\n\n")
		b.WriteString("besok\n- rencana besok 1\n- rencana besok 2</pre>")
		b.WriteString("\nBaris <code>2 sebagian: alasan</code> (atau <code>2 tidak: alasan</code>) hanya dipakai kalau rencana nomor 2 belum selesai penuh. Wajib: <code>mood: great</code> (great, okay, atau tough).")
		if vars["has_overdue_today"].text() == "true" {
			b.WriteString("\nAda task yang melewati due date, tambahkan baris <code>tantangan: ...</code>.")
		}
	}

	id, err := s.tg.SendMessageToThread(0, 0, b.String())
	if err != nil {
		return err
	}
	log.Printf("[dwm] announced %s task %s (message %d)", kind, t.ID, id)
	return s.db.SaveDwmTask(t.ID, kind, id)
}
