package dwm

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParsePlan(t *testing.T) {
	items, problems := parsePlan("+ satu\n- detail a\n- detail b\n\n+dua  dengan   spasi\nabaikan\n  + tiga")
	if len(problems) != 0 || len(items) != 3 {
		t.Fatalf("got %v %v", items, problems)
	}
	if items[0] != "satu: detail a; detail b" || items[1] != "dua dengan spasi" || items[2] != "tiga" {
		t.Fatalf("got %v", items)
	}
	if _, p := parsePlan("tanpa plus"); len(p) == 0 {
		t.Fatal("expected a problem")
	}
	if _, p := parsePlan("- yatim\n+ a"); len(p) != 1 {
		t.Fatalf("orphan detail must be a problem, got %v", p)
	}
}

func TestParseReportDefaults(t *testing.T) {
	planned := []planItem{{Aktivitas: "a"}, {Aktivitas: "b"}}
	in, problems := parseReport("+ ekstra\n- rinci\n\nbesok\n+ lanjut a\n- sisa\n+ lanjut b", planned, false)
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if in.Planned[0].Status != statusDone || in.Mood != "okay" || len(in.Extra) != 1 || len(in.Tomorrow) != 2 {
		t.Fatalf("%+v", in)
	}
	if in.Extra[0] != "ekstra: rinci" || in.Tomorrow[0] != "lanjut a: sisa" {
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

func TestParseReportInlineTomorrow(t *testing.T) {
	in, problems := parseReport("besok: satu\n- rinci", []planItem{{Aktivitas: "a"}}, false)
	if len(problems) != 0 || len(in.Tomorrow) != 1 || in.Tomorrow[0] != "satu: rinci" {
		t.Fatalf("%+v %v", in, problems)
	}
}

func TestParseReportStatus(t *testing.T) {
	planned := []planItem{{Aktivitas: "a"}, {Aktivitas: "b"}, {Aktivitas: "c"}}
	in, problems := parseReport("2 sebagian: nunggu review\n3 tidak dikerjakan: libur\nmood: Tough\nbesok\n+ x\ntantangan: <b>macet</b>", planned, true)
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
	_, problems := parseReport("1 sebagian\n4 selesai\nmood: senang\n- yatim", planned, true)
	joined := strings.Join(problems, "|")
	for _, want := range []string{"nomor 4", "butuh alasan", "mood harus", "besok", "tantangan", "Baris -"} {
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
