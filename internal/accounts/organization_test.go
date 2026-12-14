package accounts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOrganizationOfReadsTheAccountsOwnFile(t *testing.T) {
	dir := t.TempDir()
	body := `{"oauthAccount":{"organizationUuid":"org-1","emailAddress":"a@x"}}`
	if err := os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	org, email := OrganizationOf(dir)
	if org != "org-1" || email != "a@x" {
		t.Fatalf("OrganizationOf = (%q, %q), want (org-1, a@x)", org, email)
	}

	org, email = OrganizationOf(t.TempDir())
	if org != "" || email != "" {
		t.Fatalf("no file: OrganizationOf = (%q, %q), want empty", org, email)
	}
}

func TestOrganizationOfEmptyDirReadsTheHomeFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	body := `{"oauthAccount":{"organizationUuid":"org-home","emailAddress":"h@x"}}`
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if org, email := OrganizationOf(""); org != "org-home" || email != "h@x" {
		t.Fatalf("OrganizationOf(\"\") = (%q, %q), want (org-home, h@x)", org, email)
	}
}

func TestOrganizationOfIgnoresAFileWithoutAnAccount(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"a@x"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if org, email := OrganizationOf(dir); org != "" || email != "a@x" {
		t.Fatalf("got (%q, %q), want (\"\", a@x)", org, email)
	}
	if err := os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(`not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if org, email := OrganizationOf(dir); org != "" || email != "" {
		t.Fatalf("broken file: got (%q, %q), want empty", org, email)
	}
}
