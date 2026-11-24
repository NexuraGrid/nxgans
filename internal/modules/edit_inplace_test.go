package modules_test

import (
	"context"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

// linuxHtaccess is a root-owned /srv/app/.htaccess holding content.
func linuxHtaccess(content string) *porttest.FakeTransport {
	read := `p='/srv/app/.htaccess'; if [ -L "$p" ]; then exit 5; fi; if [ ! -e "$p" ]; then exit 3; fi; if [ ! -f "$p" ]; then exit 6; fi; stat -c '%f:%U:%G' -- "$p" && cat -- "$p"`
	return porttest.NewFake().On(rootEnvParents, ports.Output{Stdout: "root:root:755:/\nroot:root:755:/srv\nroot:root:755:/srv/app\n"}).
		On(read, ports.Output{Stdout: "81a4:root:root\n" + content})
}

const adoptedBody = "RewriteEngine On\nRewriteRule ^api/(.*)$ index.php [L]\n"

func TestBlockInPlaceWrapsTheLinesWhereTheyAre(t *testing.T) {
	b := modules.Block{Path: "/srv/app/.htaccess", Name: "adopted", Content: adoptedBody, InPlace: true}
	old := "Options -Indexes\nRewriteEngine On\nRewriteRule ^api/(.*)$ index.php [L]\nHeader set X-A 1\n"
	ch := onlyChange(t, b, linuxHtaccess(old))
	if ch.Summary != "wrap 2 lines in block adopted" {
		t.Fatalf("summary = %q", ch.Summary)
	}
	want := "Options -Indexes\n# BEGIN nxgans adopted\nRewriteEngine On\nRewriteRule ^api/(.*)$ index.php [L]\n# END nxgans adopted\nHeader set X-A 1\n"
	if got := string(ch.Uploads[0].Content); got != want {
		t.Fatalf("content = %q", got)
	}
	// Once wrapped, the next plan has nothing to do.
	same, err := b.Plan(context.Background(), linuxHtaccess(want))
	if err != nil || len(same) != 0 {
		t.Fatalf("got %+v err=%v", same, err)
	}
}

func TestBlockInPlaceWrapsOneLine(t *testing.T) {
	b := modules.Block{Path: "/srv/app/.htaccess", Name: "adopted", Content: "RewriteEngine On\n", InPlace: true}
	ch := onlyChange(t, b, linuxHtaccess("RewriteEngine On\nOptions -Indexes\n"))
	if ch.Summary != "wrap 1 line in block adopted" {
		t.Fatalf("summary = %q", ch.Summary)
	}
}

func TestWinBlockInPlaceWrapsTheLinesOfACRLFFile(t *testing.T) {
	b := modules.Block{Path: `C:\inetpub\shop\.htaccess`, Name: "adopted", Windows: true, Content: adoptedBody, InPlace: true}
	old := "Options -Indexes\r\nRewriteEngine On\r\nRewriteRule ^api/(.*)$ index.php [L]\r\n"
	ch := onlyChange(t, b, winFileWith(old))
	if ch.Summary != "wrap 2 lines in block adopted" {
		t.Fatalf("summary = %q", ch.Summary)
	}
	want := "Options -Indexes\r\n# BEGIN nxgans adopted\r\nRewriteEngine On\r\nRewriteRule ^api/(.*)$ index.php [L]\r\n# END nxgans adopted\r\n"
	if got := string(ch.Uploads[0].Content); got != want {
		t.Fatalf("content = %q", got)
	}
}

func TestBlockInPlaceGoesAtTheBottomWhenTheLinesAreNotThereOnce(t *testing.T) {
	for name, old := range map[string]string{
		"missing":        "Options -Indexes\n",
		"twice":          "RewriteEngine On\nRewriteRule ^api/(.*)$ index.php [L]\nX\nRewriteEngine On\nRewriteRule ^api/(.*)$ index.php [L]\n",
		"not contiguous": "RewriteEngine On\nOptions -Indexes\nRewriteRule ^api/(.*)$ index.php [L]\n",
		"inside another": "# BEGIN nxgans other\nRewriteEngine On\nRewriteRule ^api/(.*)$ index.php [L]\n# END nxgans other\n",
	} {
		t.Run(name, func(t *testing.T) {
			b := modules.Block{Path: "/srv/app/.htaccess", Name: "adopted", Content: adoptedBody, InPlace: true}
			ch := onlyChange(t, b, linuxHtaccess(old))
			want := old + "# BEGIN nxgans adopted\n" + adoptedBody + "# END nxgans adopted\n"
			if ch.Summary != "add block adopted" || string(ch.Uploads[0].Content) != want {
				t.Fatalf("summary = %q content = %q", ch.Summary, ch.Uploads[0].Content)
			}
		})
	}
}

func TestBlockInPlaceWithItsMarkersUpdatesTheBlock(t *testing.T) {
	b := modules.Block{Path: "/srv/app/.htaccess", Name: "adopted", Content: adoptedBody, InPlace: true}
	old := "RewriteEngine On\nRewriteRule ^api/(.*)$ index.php [L]\n# BEGIN nxgans adopted\nold\n# END nxgans adopted\n"
	ch := onlyChange(t, b, linuxHtaccess(old))
	want := "RewriteEngine On\nRewriteRule ^api/(.*)$ index.php [L]\n# BEGIN nxgans adopted\n" + adoptedBody + "# END nxgans adopted\n"
	if ch.Summary != "update block adopted" || string(ch.Uploads[0].Content) != want {
		t.Fatalf("summary = %q content = %q", ch.Summary, ch.Uploads[0].Content)
	}
}

func TestBlockTopAndBottomIgnoreLinesAlreadyInTheFile(t *testing.T) {
	old := "RewriteEngine On\nRewriteRule ^api/(.*)$ index.php [L]\n"
	for name, tc := range map[string]struct {
		top  bool
		want string
	}{
		"bottom": {false, old + "# BEGIN nxgans adopted\n" + adoptedBody + "# END nxgans adopted\n"},
		"top":    {true, "# BEGIN nxgans adopted\n" + adoptedBody + "# END nxgans adopted\n" + old},
	} {
		t.Run(name, func(t *testing.T) {
			b := modules.Block{Path: "/srv/app/.htaccess", Name: "adopted", Content: adoptedBody, Top: tc.top}
			ch := onlyChange(t, b, linuxHtaccess(old))
			if ch.Summary != "add block adopted" || string(ch.Uploads[0].Content) != tc.want {
				t.Fatalf("summary = %q content = %q", ch.Summary, ch.Uploads[0].Content)
			}
		})
	}
}

func TestBlockIgnoreSetEnvNameMatchesEveryValue(t *testing.T) {
	old := "SetEnv APP_MODE production\n  SetEnv APP_MODE \"two words\"  \nSetEnv APP_MODEX 1\nSetEnv APP_MODE\nSetEnv OTHER 1\nRewriteEngine On\n"
	for name, tc := range map[string]struct {
		ignore []string
		want   string
	}{
		// Left: SetEnv APP_MODEX 1, SetEnv OTHER 1, RewriteEngine On.
		"name only":      {[]string{"SetEnv APP_MODE"}, "3 lines are not managed (run nxgans adopt)"},
		"name, trimmed":  {[]string{"  SetEnv APP_MODE "}, "3 lines are not managed (run nxgans adopt)"},
		"exact lines":    {[]string{"SetEnv OTHER 1", "RewriteEngine On"}, "4 lines are not managed (run nxgans adopt)"},
		"a whole line":   {[]string{"SetEnv APP_MODE production"}, "5 lines are not managed (run nxgans adopt)"},
		"other name":     {[]string{"SetEnv APP"}, "6 lines are not managed (run nxgans adopt)"},
		"not SetEnv":     {[]string{"Header APP_MODE"}, "6 lines are not managed (run nxgans adopt)"},
		"lowercase name": {[]string{"setenv APP_MODE"}, "6 lines are not managed (run nxgans adopt)"},
	} {
		t.Run(name, func(t *testing.T) {
			b := modules.Block{Path: "/srv/app/.htaccess", Name: "cache", Content: "x\n", Report: true, Ignore: tc.ignore}
			_, notes, err := b.PlanNotes(context.Background(), linuxHtaccess(old+"# BEGIN nxgans cache\nx\n# END nxgans cache\n"))
			if err != nil || len(notes) != 1 || notes[0] != tc.want {
				t.Fatalf("notes = %q err=%v", notes, err)
			}
		})
	}
}

// A block with another comment marker holds lines too: in-place must not
// wrap them (the two blocks would undo each other on every apply).
func TestBlockInPlaceSkipsLinesOfABlockWithAnotherMarker(t *testing.T) {
	old := "// BEGIN nxgans a\nSetEnv X 1\n// END nxgans a\n"
	b := modules.Block{Path: "/srv/app/.htaccess", Name: "adopted", Content: "SetEnv X 1\n", InPlace: true}
	ch := onlyChange(t, b, linuxHtaccess(old))
	want := old + "# BEGIN nxgans adopted\nSetEnv X 1\n# END nxgans adopted\n"
	if ch.Summary != "add block adopted" || string(ch.Uploads[0].Content) != want {
		t.Fatalf("summary = %q, content = %q", ch.Summary, ch.Uploads[0].Content)
	}
	a := modules.Block{Path: "/srv/app/.htaccess", Name: "a", Content: "SetEnv X 1\n", Comment: "//"}
	for _, r := range []modules.Block{a, b} {
		if same, err := r.Plan(context.Background(), linuxHtaccess(want)); err != nil || len(same) != 0 {
			t.Fatalf("%s: got %+v err=%v", r.Name, same, err)
		}
	}
}

// Lines once outside and once inside another block appear more than once in
// the file: in-place adds the block at the bottom.
func TestBlockInPlaceWithTheLinesAlsoInsideABlock(t *testing.T) {
	old := "A\n# BEGIN nxgans o\nA\n# END nxgans o\n"
	b := modules.Block{Path: "/srv/app/.htaccess", Name: "adopted", Content: "A\n", InPlace: true}
	ch := onlyChange(t, b, linuxHtaccess(old))
	if ch.Summary != "add block adopted" || string(ch.Uploads[0].Content) != old+"# BEGIN nxgans adopted\nA\n# END nxgans adopted\n" {
		t.Fatalf("summary = %q, content = %q", ch.Summary, ch.Uploads[0].Content)
	}
}
