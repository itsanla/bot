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

func cleanItem(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > maxItemRunes {
		r = r[:maxItemRunes]
	}
	return string(r)
}

// point is a + line with the - lines written under it.
type point struct {
	title   string
	details []string
}

// text is what the form stores: "title: detail; detail".
func (p point) text() string {
	if len(p.details) == 0 {
		return cleanItem(p.title)
	}
	return cleanItem(p.title + ": " + strings.Join(p.details, "; "))
}

// addPoint appends a + line to list and returns the index of the new point.
func addPoint(list *[]point, title string) {
	*list = append(*list, point{title: strings.TrimSpace(title)})
}

// addDetail attaches a - line to the last point of list.
func addDetail(list []point, detail string) bool {
	if len(list) == 0 {
		return false
	}
	list[len(list)-1].details = append(list[len(list)-1].details, strings.TrimSpace(detail))
	return true
}

func texts(list []point) []string {
	out := make([]string, 0, len(list))
	for _, p := range list {
		if t := p.text(); t != "" {
			out = append(out, t)
		}
	}
	return out
}

const detailProblem = "Baris - harus berada di bawah baris + (itu detail dari poin di atasnya)."

// parsePlan reads a Plan reply: every + line is one planned activity and the - lines under
// it are its details.
func parsePlan(text string) (items []string, problems []string) {
	var list []point
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if m := plusLine.FindStringSubmatch(line); m != nil {
			addPoint(&list, m[1])
		} else if m := minusLine.FindStringSubmatch(line); m != nil {
			if !addDetail(list, m[1]) {
				problems = append(problems, detailProblem)
			}
		}
	}
	items = texts(list)
	if len(items) == 0 {
		problems = append(problems, "Tidak ada baris yang diawali +. Satu baris + satu rencana.")
	}
	return items, problems
}

type reportInput struct {
	Planned    []planItem // plan items with the status given in the reply (default Selesai)
	Extra      []string
	Tomorrow   []string
	Mood       string
	MoodGiven  bool
	Challenges string
}

// parseReport reads a Report reply against the planned items of the task.
//
//   - poin                          activity done that was not planned
//   - detail                        detail of the + point above it
//     2 selesai|sebagian|tidak [: catatan]   status of planned item 2 (default selesai)
//     mood: great|okay|tough          default okay
//     tantangan: teks                 required when a task is overdue
//     besok                           from here on + and - lines are tomorrow's plan (required);
//     "besok: teks" adds one tomorrow point directly
func parseReport(text string, planned []planItem, hasOverdue bool) (reportInput, []string) {
	in := reportInput{Mood: "okay"}
	in.Planned = make([]planItem, len(planned))
	for i, p := range planned {
		in.Planned[i] = planItem{Aktivitas: p.Aktivitas, Status: statusDone}
	}
	var problems []string
	var extra, next []point
	inTomorrow := false

	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		list := &extra
		if inTomorrow {
			list = &next
		}
		if m := plusLine.FindStringSubmatch(line); m != nil {
			addPoint(list, m[1])
		} else if m := minusLine.FindStringSubmatch(line); m != nil {
			if !addDetail(*list, m[1]) {
				problems = append(problems, detailProblem)
			}
		} else if m := tomorrow.FindStringSubmatch(line); m != nil {
			inTomorrow = true
			if strings.TrimSpace(m[1]) != "" {
				addPoint(&next, m[1])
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
			in.Mood, in.MoodGiven = mood, true
		} else if m := problemLine.FindStringSubmatch(line); m != nil {
			in.Challenges = strings.TrimSpace(m[1])
		}
	}
	in.Extra, in.Tomorrow = texts(extra), texts(next)

	for i, p := range in.Planned {
		if p.Status != statusDone && p.Catatan == "" {
			word := strings.ToLower(strings.Fields(p.Status)[0])
			problems = append(problems, fmt.Sprintf("Rencana %d: status %s butuh alasan, tulis \"%d %s: alasan\".", i+1, word, i+1, word))
		}
	}
	if len(in.Tomorrow) == 0 {
		problems = append(problems, "Rencana besok kosong. Tulis baris \"besok\", lalu poin + di bawahnya.")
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
