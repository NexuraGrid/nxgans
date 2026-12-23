package modules_test

import (
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

func TestFilesAndTemplatesPlanTogether(t *testing.T) {
	for _, r := range []ports.Resource{modules.File{}, modules.Template{}} {
		if p, ok := r.(ports.Together); !ok || !p.PlansTogether() {
			t.Errorf("%T does not plan together", r)
		}
	}
}
