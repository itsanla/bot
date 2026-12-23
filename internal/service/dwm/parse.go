package dwm

import (
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"strings"
)

const (
	statusDone    = "Selesai"
	statusPartial = "Sebagian"
	statusNone    = "Tidak dikerjakan"

	maxItemRunes = 255
)

// planItem is one entry of the daily_plan variable, in the shape the dailymonitor MFE saves.
type planItem struct {
	Aktivitas string `json:"aktivitas"`
	Status    string `json:"status,omitempty"`
	Catatan   string `json:"catatan,omitempty"`
	Unplanned bool   `json:"unplanned,omitempty"`
}

type tomorrowItem struct {
	Aktivitas string `json:"aktivitas"`
}

var (
	plusLine    = regexp.MustCompile(`^\+\s*(.+)$`)
	minusLine   = regexp.MustCompile(`^-\s*(.+)$`)
	statusLine  = regexp.MustCompile(`(?i)^(\d+)\s+(selesai|sebagian|tidak(?:\s+dikerjakan)?)\s*(?::\s*(.*))?$`)
	moodLine    = regexp.MustCompile(`(?i)^mood\s*:\s*(\S+)\s*$`)
	problemLine = regexp.MustCompile(`(?i)^tantangan\s*:\s*(.+)$`)
	tomorrow    = regexp.MustCompile(`(?i)^besok\s*(?::\s*(.*))?$`)
)

func isTomorrow(s string) bool {
	return strings.EqualFold(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), ":")), "besok")
}

func cleanItem(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > maxItemRunes {
		r = r[:maxItemRunes]
	}
	return string(r)
}

// group collects the items of one section. "+ kategori" opens a group and every "- poin" under it
// is one item, stored as "[kategori] poin". A + line with no - lines is one item by itself, and a
// - line before any + line is an item without a category.
type group struct {
	items []string
	title string
	open  bool // the current + line has no - line yet
}

func (g *group) category(title string) {
	g.flush()
	g.title, g.open = cleanItem(title), true
}

// flush turns a + line that never got a - line into an item of its own.
func (g *group) flush() {
	if g.open && g.title != "" {
		g.items = append(g.items, g.title)
	}
	g.open = false
}

func (g *group) item(text string) {
	text = cleanItem(text)
	if text == "" {
		return
	}
	g.open = false
	if g.title != "" {
		text = cleanItem("[" + g.title + "] " + text)
	}
	g.items = append(g.items, text)
}

func (g *group) done() []string {
	g.flush()
	return g.items
}

var okLine = regexp.MustCompile(`(?i)^(ok|oke)$`)

// parsePlan reads a Plan reply: "+ kategori" with "- poin" lines under it. When the draft (the
// plan the user filled in as tomorrow's plan in the last report) is not empty, a first line "ok"
// keeps the draft and the + and - lines after it are added to it. Without "ok" the reply
// replaces the draft entirely.
func parsePlan(text string, draft []string) (items []string, problems []string) {
	var g group
	useDraft := false
	started := false
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if !started {
			started = true
			if okLine.MatchString(line) {
				useDraft = true
				continue
			}
		}
		if m := plusLine.FindStringSubmatch(line); m != nil {
			g.category(m[1])
		} else if m := minusLine.FindStringSubmatch(line); m != nil {
			g.item(m[1])
		}
	}
	items = g.done()
	if useDraft {
		if len(draft) == 0 {
			problems = append(problems, "Tidak ada rencana dari laporan kemarin untuk dipakai. Tulis \"+ kategori\" lalu satu baris \"- poin\" untuk tiap poin.")
			return nil, problems
		}
		items = append(append([]string{}, draft...), items...)
	}
	if len(items) == 0 {
		problems = append(problems, "Tidak ada poin. Tulis \"ok\" untuk memakai rencana kemarin, atau \"+ kategori\" lalu satu baris \"- poin\" untuk tiap poin.")
	}
	return items, problems
}

type reportInput struct {
	Planned    []planItem // plan items with the status given in the reply (default Selesai)
	Extra      []string
	Tomorrow   []string
	Mood       string
	Challenges string
}

// parseReport reads a Report reply against the planned items of the task. "+ kategori" with
// "- poin" lines under it lists activities done that were not planned. A line "N selesai",
// "N sebagian: alasan" or "N tidak: alasan" sets the status of planned item N (default selesai).
// "mood: great|okay|tough" is required and "tantangan: teks" is required when a task is
// overdue. The line "besok" (or "+ besok") starts tomorrow's plan, which is required: the +
// and - lines after it are tomorrow's items.
func parseReport(text string, planned []planItem, hasOverdue bool) (reportInput, []string) {
	var in reportInput
	in.Planned = make([]planItem, len(planned))
	for i, p := range planned {
		in.Planned[i] = planItem{Aktivitas: p.Aktivitas, Status: statusDone}
	}
	var problems []string
	var extra, next group
	inTomorrow := false

	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		g := &extra
		if inTomorrow {
			g = &next
		}
		if m := plusLine.FindStringSubmatch(line); m != nil {
			if isTomorrow(m[1]) {
				extra.flush()
				inTomorrow = true
				continue
			}
			g.category(m[1])
		} else if m := minusLine.FindStringSubmatch(line); m != nil {
			g.item(m[1])
		} else if m := tomorrow.FindStringSubmatch(line); m != nil {
			extra.flush()
			inTomorrow = true
			if strings.TrimSpace(m[1]) != "" {
				next.item(m[1])
			}
		} else if m := statusLine.FindStringSubmatch(line); m != nil {
			var n int
			fmt.Sscanf(m[1], "%d", &n)
			if n < 1 || n > len(planned) {
				problems = append(problems, fmt.Sprintf("Tidak ada rencana nomor %d.", n))
				continue
			}
			st := statusPartial
			switch strings.ToLower(strings.Fields(m[2])[0]) {
			case "selesai":
				st = statusDone
			case "tidak":
				st = statusNone
			}
			in.Planned[n-1].Status = st
			in.Planned[n-1].Catatan = cleanItem(m[3])
		} else if m := moodLine.FindStringSubmatch(line); m != nil {
			mood := strings.ToLower(m[1])
			if mood != "great" && mood != "okay" && mood != "tough" {
				problems = append(problems, "mood harus great, okay, atau tough.")
				continue
			}
			in.Mood = mood
		} else if m := problemLine.FindStringSubmatch(line); m != nil {
			in.Challenges = strings.TrimSpace(m[1])
		}
	}
	in.Extra, in.Tomorrow = extra.done(), next.done()

	for i, p := range in.Planned {
		if p.Status != statusDone && p.Catatan == "" {
			word := strings.ToLower(strings.Fields(p.Status)[0])
			problems = append(problems, fmt.Sprintf("Rencana %d: status %s butuh alasan, tulis \"%d %s: alasan\".", i+1, word, i+1, word))
		}
	}
	if len(in.Tomorrow) == 0 {
		problems = append(problems, "Rencana besok kosong. Tulis baris \"besok\", lalu satu baris \"- poin\" untuk tiap rencana.")
	}
	if in.Mood == "" {
		problems = append(problems, "mood belum diisi, tulis \"mood: great\", \"mood: okay\", atau \"mood: tough\".")
	}
	if hasOverdue && in.Challenges == "" {
		problems = append(problems, "Ada task yang melewati due date, tulis \"tantangan: ...\".")
	}
	return in, problems
}

func (in reportInput) variables() (map[string]string, error) {
	items := make([]planItem, 0, len(in.Planned)+len(in.Extra))
	items = append(items, in.Planned...)
	for _, e := range in.Extra {
		items = append(items, planItem{Aktivitas: e, Status: statusDone, Unplanned: true})
	}
	plan, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	tm := make([]tomorrowItem, len(in.Tomorrow))
	for i, t := range in.Tomorrow {
		tm[i] = tomorrowItem{Aktivitas: t}
	}
	tomorrowJSON, err := json.Marshal(tm)
	if err != nil {
		return nil, err
	}
	vars := map[string]string{
		"daily_plan":          string(plan),
		"tomorrow_daily_plan": string(tomorrowJSON),
		"mood_today":          in.Mood,
	}
	if in.Challenges != "" {
		vars["challenges_note"] = "<p>" + html.EscapeString(in.Challenges) + "</p>"
	}
	return vars, nil
}

func planVariables(items []string) (map[string]string, error) {
	out := make([]tomorrowItem, len(items))
	for i, it := range items {
		out[i] = tomorrowItem{Aktivitas: it}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return map[string]string{"daily_plan": string(b)}, nil
}

// draftOf lists the activities of the daily_plan variable of a Plan task, which the process
// prefills from the tomorrow plan of the last report.
func draftOf(raw string) []string {
	var out []string
	for _, p := range plannedOf(raw) {
		out = append(out, cleanItem(p.Aktivitas))
	}
	return out
}

// plannedOf reads the daily_plan variable of a Report task, keeping only planned items.
func plannedOf(raw string) []planItem {
	var all []planItem
	if json.Unmarshal([]byte(raw), &all) != nil {
		return nil
	}
	var out []planItem
	for _, p := range all {
		if !p.Unplanned && strings.TrimSpace(p.Aktivitas) != "" {
			out = append(out, planItem{Aktivitas: p.Aktivitas})
		}
	}
	return out
}
