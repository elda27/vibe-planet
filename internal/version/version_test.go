package version

import "testing"

func TestDisplayVersionStripsLeadingVFromSemver(t *testing.T) {
	origVer, origCommit := Version, Commit
	t.Cleanup(func() {
		Version = origVer
		Commit = origCommit
	})

	cases := []struct {
		name    string
		version string
		commit  string
		want    string
	}{
		{name: "bare semver", version: "0.1.21", commit: "", want: "0.1.21"},
		{name: "v-prefixed semver", version: "v0.1.21", commit: "", want: "0.1.21"},
		{name: "v-prefixed semver with commit", version: "v0.1.21", commit: "abcdef123456", want: "0.1.21+abcdef1"},
		{name: "v-prefixed prerelease", version: "v1.2.3-rc.1", commit: "", want: "1.2.3-rc.1"},
		{name: "branch name starting with v", version: "vnext", commit: "", want: "vnext"},
		{name: "empty defaults to dev", version: "", commit: "", want: "dev"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			Version = tc.version
			Commit = tc.commit
			if got := DisplayVersion(); got != tc.want {
				t.Fatalf("DisplayVersion() = %q, want %q", got, tc.want)
			}
		})
	}
}
