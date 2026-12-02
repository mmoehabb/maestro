package store

import (
	"context"
	"testing"
)

func TestProjectsListing(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, t.TempDir()+"/maestro.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	projects, err := s.Projects(ctx)
	if err != nil || len(projects) != 0 {
		t.Fatalf("fresh listing: %v %v", projects, err)
	}
	first, err := s.EnsureProject(ctx, Project{Root: "/tmp/one", Remote: "", DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.EnsureProject(ctx, Project{Root: "/tmp/two", Remote: "", DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.EnsureProject(ctx, Project{Root: "/tmp/one", Remote: "", DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != first.ID {
		t.Fatalf("EnsureProject changed identity: %d != %d", again.ID, first.ID)
	}
	projects, err = s.Projects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 2 || projects[0].ID != first.ID || projects[1].ID != second.ID {
		t.Fatalf("listing: %+v", projects)
	}
}
