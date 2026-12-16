package git

import (
	"context"
	"strings"
)

// Branches contains refs available in the checkout without fetching.
type Branches struct {
	Local  []string `json:"local"`
	Remote []string `json:"remote"`
}

func (r Repo) Branches(ctx context.Context) (Branches, error) {
	branches := Branches{Local: []string{}, Remote: []string{}}
	out, err := run(ctx, r.Root, "for-each-ref", "--sort=refname",
		"--format=%(refname)%09%(symref)", "refs/heads", "refs/remotes")
	if err != nil {
		return branches, err
	}
	for line := range strings.SplitSeq(out, "\n") {
		ref, target, _ := strings.Cut(line, "\t")
		if target != "" {
			continue
		}
		if name, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
			branches.Local = append(branches.Local, name)
		} else if name, ok := strings.CutPrefix(ref, "refs/remotes/"); ok {
			branches.Remote = append(branches.Remote, name)
		}
	}
	return branches, nil
}
