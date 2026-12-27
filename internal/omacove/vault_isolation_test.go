package omacove

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

// #9: loading a vault that has no file yet writes nothing – no sample values, and above all
// no save, which would replace every vault value in the secret store.
func TestLoadVaultWritesNothing(t *testing.T) {
	mem := useMemSecrets(t)
	mem.items[secretsKey] = []byte(`{"vault:REAL_TOKEN":"keep-me","jira:i1":"tok"}`)
	before := maps.Clone(mem.items)
	path := filepath.Join(t.TempDir(), "vault.json")
	v, err := LoadVault(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Entries) != 0 || v.Get("MYDEALZ_KEYWORD") != "" {
		t.Fatalf("sample entries: %v", v.Entries)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("LoadVault wrote the vault file")
	}
	if !maps.EqualFunc(before, mem.items, bytes.Equal) {
		t.Fatalf("the secret store changed: %s", mem.items[secretsKey])
	}
}

// #9: `omacove -config X check|vars` on a fresh configuration never writes the secret
// store, even where Jira instances are imported from ~/.jira-quick-access.
func TestCLINeverWritesSecrets(t *testing.T) {
	mem := useMemSecrets(t)
	mem.items[secretsKey] = []byte(`{"vault:REAL_TOKEN":"keep-me","jira:real":"tok"}`)
	before := maps.Clone(mem.items)
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeTree(t, home, map[string]string{
		".jira-quick-access/config.json": `{"instances":[{"id":"x","base_url":"https://x.example.com","api_token":"imported"}]}`,
	})
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	widget := filepath.Join(t.TempDir(), "hello.jsx")
	_ = os.WriteFile(widget, []byte(`export const command = "echo hi"; export const render = ({output}) => output;`), 0o644)
	var out, errOut bytes.Buffer
	RunCLI(cfgPath, []string{"vars"}, &out, &errOut)
	RunCLI(cfgPath, []string{"check", widget}, &out, &errOut)
	if !maps.EqualFunc(before, mem.items, bytes.Equal) {
		t.Fatalf("the CLI changed the secret store: %s\n%s", mem.items[secretsKey], errOut.String())
	}
	if _, err := os.Stat(cfgPath + ".vault.json"); !os.IsNotExist(err) {
		t.Fatal("the CLI wrote a vault file")
	}
}

// #9: a configuration other than the default has a secret store of its own.
func TestSecretsServicePerConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if got := secretsServiceFor(DefaultConfigPath()); got != secretsService {
		t.Fatalf("default: %q", got)
	}
	if got := secretsServiceFor(""); got != secretsService {
		t.Fatalf("empty: %q", got)
	}
	a, b := secretsServiceFor("/tmp/a/config.json"), secretsServiceFor("/tmp/b/config.json")
	if a == secretsService || b == secretsService || a == b {
		t.Fatalf("not separate: %q %q", a, b)
	}
	// A store a test put in place stays where it is.
	mem := useMemSecrets(t)
	useSecretsFor("/tmp/a/config.json")
	if secretStore.backend != secretBackend(mem) {
		t.Fatal("useSecretsFor replaced the test's store")
	}
}
