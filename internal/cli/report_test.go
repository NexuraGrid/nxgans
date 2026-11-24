package cli

import (
	"bytes"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/domain"
)

func TestPrintReportShowsNotesWithoutCountingThem(t *testing.T) {
	var out bytes.Buffer
	printReport(&out, domain.HostReport{Host: "web1", Resources: []domain.ResourceReport{
		{Resource: `env-file[C:\app\.env]`, Notes: []string{"2 variables are not managed: B, C (run nxgans adopt)"}},
	}}, "plan", false)
	want := "  ? env-file[C:\\app\\.env]: 2 variables are not managed: B, C (run nxgans adopt)\nweb1: no changes\n"
	if out.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}
