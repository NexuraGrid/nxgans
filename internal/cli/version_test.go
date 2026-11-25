package cli

import "testing"

func TestModuleVersion(t *testing.T) {
	const rev = "b171608a0f892a54e4905cf0dcf505c3d5d03002"
	cases := []struct{ main, want string }{
		{"v1.0.0", "v1.0.0"},
		{"v1.0.0+dirty", "v1.0.0"},
		{"v1.0.1-0.20261125023839-b171608a0f89", "v1.0.0-dev"},
		{"v1.0.1-0.20261125023839-b171608a0f89+dirty", "v1.0.0-dev"},
		{"v1.2.0-rc.1.0.20261125023839-b171608a0f89", "v1.2.0-rc.1-dev"},
		{"v0.0.0-20261125023839-b171608a0f89", "dev"},
		{"(devel)", "dev"},
		{"", "dev"},
	}
	for _, c := range cases {
		if got := moduleVersion(c.main, rev); got != c.want {
			t.Errorf("moduleVersion(%q) = %q, want %q", c.main, got, c.want)
		}
	}
}
