package dwm

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParsePlan(t *testing.T) {
	items, problems := parsePlan("+ personal\n- buat bot\n- tes bot\n\n+ alursekolah\n- classroom\nabaikan\n+ sendiri", nil)
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	want := []string{"[personal] buat bot", "[personal] tes bot", "[alursekolah] classroom", "sendiri"}
	if strings.Join(items, "|") != strings.Join(want, "|") {
		t.Fatalf("got %v", items)
	}
	if got, _ := parsePlan("- tanpa kategori\n- dua", nil); len(got) != 2 || got[0] != "tanpa kategori" {
		t.Fatalf("got %v", got)
	}
	if _, p := parsePlan("tanpa tanda", nil); len(p) == 0 {
		t.Fatal("expected a problem")
	}
}

func TestParseReportDefaults(t *testing.T) {
	planned := []planItem{{Aktivitas: "a"}, {Aktivitas: "b"}}
	in, problems := parseReport("+ lain\n- ekstra\n\nbesok\n- lanjut a\n- lanjut b\nmood: okay", planned, false)
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if in.Planned[0].Status != statusDone || in.Mood != "okay" || len(in.Extra) != 1 || len(in.Tomorrow) != 2 {
		t.Fatalf("%+v", in)
	}
	if in.Extra[0] != "[lain] ekstra" || in.Tomorrow[0] != "lanjut a" || in.Tomorrow[1] != "lanjut b" {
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

func TestParseReportTomorrowForms(t *testing.T) {
	for _, text := range []string{
		"besok\n+ satu\n+ dua\nmood: okay",
		"+ besok\n- satu\n- dua\nmood: okay",
		"Besok:\n- satu\n- dua\nmood: okay",
		"besok: satu\n- dua\nmood: okay",
	} {
		in, problems := parseReport(text, []planItem{{Aktivitas: "a"}}, false)
		if len(problems) != 0 || strings.Join(in.Tomorrow, "|") != "satu|dua" {
			t.Errorf("%q => %+v %v", text, in.Tomorrow, problems)
		}
	}
	in, _ := parseReport("besok\n+ alursekolah\n- backup\n- arsitektur", nil, false)
	if strings.Join(in.Tomorrow, "|") != "[alursekolah] backup|[alursekolah] arsitektur" {
		t.Fatalf("%v", in.Tomorrow)
	}
}

func TestParseReportStatus(t *testing.T) {
	planned := []planItem{{Aktivitas: "a"}, {Aktivitas: "b"}, {Aktivitas: "c"}}
	in, problems := parseReport("2 sebagian: nunggu review\n3 tidak dikerjakan: libur\nmood: Tough\nbesok\n- x\ntantangan: <b>macet</b>", planned, true)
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
	_, problems := parseReport("1 sebagian\n4 selesai\nmood: senang", planned, true)
	joined := strings.Join(problems, "|")
	for _, want := range []string{"nomor 4", "butuh alasan", "mood harus", "besok", "tantangan"} {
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

func TestParseReportMoodRequired(t *testing.T) {
	_, problems := parseReport("besok\n- x", []planItem{{Aktivitas: "a"}}, false)
	if len(problems) != 1 || !strings.Contains(problems[0], "mood belum diisi") {
		t.Fatalf("got %v", problems)
	}
}

func TestParsePlanDraft(t *testing.T) {
	draft := []string{"[personal] a", "[alursekolah] b"}
	items, problems := parsePlan("ok", draft)
	if len(problems) != 0 || strings.Join(items, "|") != "[personal] a|[alursekolah] b" {
		t.Fatalf("%v %v", items, problems)
	}
	items, _ = parsePlan("OK\n+ baru\n- c", draft)
	if strings.Join(items, "|") != "[personal] a|[alursekolah] b|[baru] c" {
		t.Fatalf("%v", items)
	}
	items, _ = parsePlan("+ lain\n- d", draft)
	if strings.Join(items, "|") != "[lain] d" {
		t.Fatalf("%v", items)
	}
	if _, p := parsePlan("ok", nil); len(p) == 0 {
		t.Fatal("expected a problem without draft")
	}
	if got := draftOf(`[{"aktivitas":"x"},{"aktivitas":"y","unplanned":true},{"aktivitas":" "}]`); len(got) != 1 || got[0] != "x" {
		t.Fatalf("%v", got)
	}
}
