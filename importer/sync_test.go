package importer

import "testing"

func TestCleanRemote(t *testing.T) {
	for in, want := range map[string]string{
		"https://git.example.org/team/docs.git":               "https://git.example.org/team/docs.git",
		"https://robin:s3cret@git.example.org/team/docs.git":  "https://git.example.org/team/docs.git",
		"https://token@git.example.org/team/docs.git?key=x#y": "https://git.example.org/team/docs.git",
		"ssh://git@git.example.org:2222/team/docs.git":        "ssh://git.example.org:2222/team/docs.git",
		"git@git.example.org:team/docs.git":                   "git@git.example.org:team/docs.git",
		"/srv/git/docs.git":                                   "/srv/git/docs.git",
		"":                                                    "",
	} {
		if got := cleanRemote(in); got != want {
			t.Errorf("cleanRemote(%q) = %q, want %q", in, got, want)
		}
	}
}
