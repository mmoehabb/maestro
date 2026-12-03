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

func TestHideProject(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, t.TempDir()+"/maestro.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	project, err := s.EnsureProject(ctx, Project{Root: "/tmp/one", DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.HideProject(ctx, project.ID); err != nil {
		t.Fatal(err)
	}
	projects, err := s.Projects(ctx)
	if err != nil || len(projects) != 0 {
		t.Fatalf("hidden project still listed: %+v %v", projects, err)
	}
	if err := s.HideProject(ctx, project.ID+7); err == nil {
		t.Fatal("hiding a missing project succeeded")
	}
	// Re-adding the same directory unhides it.
	again, err := s.EnsureProject(ctx, Project{Root: "/tmp/one", DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	projects, err = s.Projects(ctx)
	if err != nil || len(projects) != 1 || projects[0].ID != again.ID {
		t.Fatalf("re-added project not visible: %+v %v", projects, err)
	}
}
