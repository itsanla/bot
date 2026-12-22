package dwm

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParsePlan(t *testing.T) {
	items, problems := parsePlan("+ satu\n+dua  dengan   spasi\nabaikan\n  + tiga")
	if len(problems) != 0 || len(items) != 3 || items[1] != "dua dengan spasi" || items[2] != "tiga" {
		t.Fatalf("got %v %v", items, problems)
	}
	if _, p := parsePlan("tanpa plus"); len(p) == 0 {
		t.Fatal("expected a problem")
	}
}

func TestParseReportDefaults(t *testing.T) {
	planned := []planItem{{Aktivitas: "a"}, {Aktivitas: "b"}}
	in, problems := parseReport("+ ekstra\nbesok: lanjut a\nbesok: lanjut b", planned, false)
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if in.Planned[0].Status != statusDone || in.Mood != "okay" || len(in.Extra) != 1 || len(in.Tomorrow) != 2 {
		t.Fatalf("%+v", in)
	}
	vars, err := in.variables()
	if err != nil {
		t.Fatal(err)
	}
	var plan []map[string]interface{}
	if err := json.Unmarshal([]byte(vars["daily_plan"]), &plan); err != nil || len(plan) != 3 {
		t.Fatalf("%v %v", plan, err)
	}
	if plan[2]["unplanned"] != true || plan[2]["status"] != statusDone {
		t.Fatalf("%v", plan[2])
	}
	if _, ok := vars["challenges_note"]; ok {
		t.Fatal("challenges_note must be absent")
	}
}

func TestParseReportStatus(t *testing.T) {
	planned := []planItem{{Aktivitas: "a"}, {Aktivitas: "b"}, {Aktivitas: "c"}}
	in, problems := parseReport("- 2 sebagian: nunggu review\n- 3 tidak dikerjakan: libur\nmood: Tough\nbesok: x\ntantangan: <b>macet</b>", planned, true)
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if in.Planned[1].Status != statusPartial || in.Planned[1].Catatan != "nunggu review" || in.Planned[2].Status != statusNone || in.Mood != "tough" {
		t.Fatalf("%+v", in)
	}
	vars, _ := in.variables()
	if !strings.Contains(vars["challenges_note"], "&lt;b&gt;macet") {
		t.Fatal(vars["challenges_note"])
	}
}

func TestParseReportProblems(t *testing.T) {
	planned := []planItem{{Aktivitas: "a"}}
	_, problems := parseReport("- 1 sebagian\n- 4 selesai\nmood: senang", planned, true)
	joined := strings.Join(problems, "|")
	for _, want := range []string{"nomor 4", "butuh catatan", "mood harus", "besok", "tantangan"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing problem %q in %q", want, joined)
		}
	}
}

func TestPlannedOf(t *testing.T) {
	got := plannedOf(`[{"aktivitas":"a","status":null},{"aktivitas":"x","unplanned":true},{"aktivitas":" "}]`)
	if len(got) != 1 || got[0].Aktivitas != "a" {
		t.Fatalf("%v", got)
	}
}
