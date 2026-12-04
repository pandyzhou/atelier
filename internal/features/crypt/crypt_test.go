package crypt

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/egoist/mygo/ui"

	"github.com/pandyzhou/atelier/internal/store"
)

// keyFile writes a new post-quantum key to dir and returns its path and the
// identity.
func keyFile(t *testing.T, dir, name string) (string, *age.HybridIdentity) {
	t.Helper()
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	text := "# created: test\n# public key: " + id.Recipient().String() + "\n" + id.String() + "\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, id
}

// backup writes a zip like Hermes's: state.db and a folder of skills.
func backup(t *testing.T, path string) {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, body := range map[string]string{"state.db": strings.Repeat("db", 5000), "skills/a.md": "# a", "skills/b/c.md": "c", ".env": "TOKEN=x"} {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(body))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// left are the files in dir.
func left(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// TestKey encrypts a backup to a post-quantum key and decrypts it beside
// itself, checking the zip; then what goes wrong is said, and nothing half
// written stays.
func TestKey(t *testing.T) {
	dir := t.TempDir()
	keys := t.TempDir()
	key, id := keyFile(t, keys, "mine.key")
	other, _ := keyFile(t, keys, "other.key")
	zipPath := filepath.Join(dir, "hermes.zip")
	backup(t, zipPath)
	original, _ := os.ReadFile(zipPath)

	r, err := Run(zipPath, Secret{KeyFile: key}, false)
	if err != nil || r.Operation != Encrypt || r.Output != zipPath+".age" || r.Size == 0 {
		t.Fatalf("encrypting: %+v, %v", r, err)
	}
	locked, _ := os.ReadFile(r.Output)
	if !bytes.HasPrefix(locked, []byte("age-encryption.org/v1\n-> mlkem768x25519 ")) {
		t.Fatalf("not encrypted to the post-quantum key: %q", locked[:60])
	}
	// The official library opens it with the key.
	plain, err := age.Decrypt(bytes.NewReader(locked), id)
	if err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	got.ReadFrom(plain)
	if !bytes.Equal(got.Bytes(), original) {
		t.Fatal("what age decrypts is not the file")
	}

	// It is there already: not replaced unless asked.
	if _, err := Run(r.Output, Secret{KeyFile: key}, false); !errors.Is(err, ErrExists) {
		t.Fatalf("over the zip there: %v", err)
	}
	os.Remove(zipPath)
	d, err := Run(r.Output, Secret{KeyFile: key}, false)
	if err != nil || d.Operation != Decrypt || d.Output != zipPath {
		t.Fatalf("decrypting: %+v, %v", d, err)
	}
	if back, _ := os.ReadFile(zipPath); !bytes.Equal(back, original) || d.Size != int64(len(original)) {
		t.Fatal("decrypted, the file is not what it was")
	}
	if z := d.Zip; z == nil || !z.OK || z.Files != 4 || !slices.Equal(z.Top, []string{".env", "skills/", "state.db"}) {
		t.Fatalf("zip check %+v", d.Zip)
	}
	if _, err := Run(r.Output, Secret{KeyFile: key}, true); err != nil {
		t.Fatalf("replacing when asked: %v", err)
	}
	if pub, err := PublicKey(key); err != nil || pub != id.Recipient().String() || !strings.HasPrefix(pub, "age1pq1") {
		t.Fatalf("public key %q, %v", pub, err)
	}

	os.Remove(zipPath)
	want := []string{"hermes.zip.age"}
	fails := []struct {
		name string
		s    Secret
		file func() string
		err  error
	}{
		{"another key", Secret{KeyFile: other}, func() string { return r.Output }, ErrWrongKey},
		{"a password", Secret{Password: "x"}, func() string { return r.Output }, ErrNeedsKey},
		{"no key", Secret{KeyFile: filepath.Join(keys, "gone.key")}, func() string { return r.Output }, ErrNoKey},
		{"not a key", Secret{KeyFile: zipPath + ".age"}, func() string { return r.Output }, ErrBadKey},
		{"cut short", Secret{KeyFile: key}, func() string {
			path := filepath.Join(dir, "short.zip.age")
			os.WriteFile(path, locked[:len(locked)-100], 0o644)
			return path
		}, ErrDamaged},
		{"a byte changed", Secret{KeyFile: key}, func() string {
			path := filepath.Join(dir, "flipped.zip.age")
			bad := slices.Clone(locked)
			bad[len(bad)-50] ^= 1
			os.WriteFile(path, bad, 0o644)
			return path
		}, ErrDamaged},
		{"header cut", Secret{KeyFile: key}, func() string {
			path := filepath.Join(dir, "header.zip.age")
			os.WriteFile(path, locked[:40], 0o644)
			return path
		}, ErrDamaged},
		{"not age", Secret{KeyFile: key}, func() string {
			path := filepath.Join(dir, "plain.zip.age")
			os.WriteFile(path, []byte("PK\x03\x04 just a zip"), 0o644)
			return path
		}, ErrNotAge},
	}
	for _, f := range fails {
		path := f.file()
		if path != r.Output {
			want = append(want, filepath.Base(path))
		}
		if _, err := Run(path, f.s, false); !errors.Is(err, f.err) {
			t.Errorf("%s: %v, want %v", f.name, err, f.err)
		}
	}
	slices.Sort(want)
	if got := left(t, dir); !slices.Equal(got, want) {
		t.Errorf("left behind %q, want %q", got, want)
	}
}

// TestPassword locks with a password, and says when it is wrong or the file
// wants a key.
func TestPassword(t *testing.T) {
	dir := t.TempDir()
	key, _ := keyFile(t, t.TempDir(), "k.key")
	path := filepath.Join(dir, "notes.txt")
	os.WriteFile(path, []byte("秘密"), 0o644)
	s := Secret{Password: "正确 horse", workFactor: 10}
	r, err := Run(path, s, false)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(path)
	if _, err := Run(r.Output, Secret{Password: "wrong"}, false); !errors.Is(err, ErrWrongPass) {
		t.Errorf("wrong password: %v", err)
	}
	if _, err := Run(r.Output, Secret{KeyFile: key}, false); !errors.Is(err, ErrNeedsPass) {
		t.Errorf("a key on a password's file: %v", err)
	}
	d, err := Run(r.Output, Secret{Password: "正确 horse"}, false)
	if err != nil || d.Zip != nil {
		t.Fatalf("decrypting: %+v, %v", d, err)
	}
	if got, _ := os.ReadFile(path); string(got) != "秘密" {
		t.Fatalf("decrypted %q", got)
	}
}

// TestRecipients encrypts to someone else's public key, without a key of
// one's own, and decrypts armored files.
func TestRecipients(t *testing.T) {
	dir, keys := t.TempDir(), t.TempDir()
	theirs, id := keyFile(t, keys, "theirs.key")
	path := filepath.Join(dir, "a.bin")
	os.WriteFile(path, []byte{1, 2, 3}, 0o644)
	s := Secret{KeyFile: filepath.Join(keys, "none.key"), Recipients: "# them\n" + id.Recipient().String() + "\n"}
	if _, err := Run(path, s, false); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(path, Secret{Recipients: "age1nonsense"}, true); !errors.Is(err, ErrBadRecipient) {
		t.Errorf("a bad public key: %v", err)
	}
	locked, _ := os.ReadFile(path + ".age")
	var armored bytes.Buffer
	w := armor.NewWriter(&armored)
	w.Write(locked)
	w.Close()
	os.WriteFile(path+".age", armored.Bytes(), 0o644)
	os.Remove(path)
	if _, err := Run(path+".age", Secret{KeyFile: theirs}, false); err != nil {
		t.Fatalf("armored: %v", err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, []byte{1, 2, 3}) {
		t.Fatalf("decrypted %v", got)
	}
}

// TestPage drops files on the page: a backup is decrypted, asked about when
// its zip is there, deleted from the page; a missing key is asked for; a
// password must be typed twice alike to encrypt.
func TestPage(t *testing.T) {
	dir, keys := t.TempDir(), t.TempDir()
	key, _ := keyFile(t, keys, "hermes.key")
	zipPath := filepath.Join(dir, "hermes.zip")
	backup(t, zipPath)
	if _, err := Run(zipPath, Secret{KeyFile: key}, false); err != nil {
		t.Fatal(err)
	}
	asked := 0
	var menu []bool
	c := New(store.Open(t.TempDir()), Options{
		Background: func(work func() func()) { work()() },
		PickKey:    func() string { asked++; return key },
		Menu:       func(on bool) error { menu = append(menu, on); return nil },
	})
	c.SetKeyFile(filepath.Join(keys, "gone.key"))
	tt := ui.NewTester(c.View, 1100, 800)
	if !tt.HasText("找不到这个私钥文件，请选一个") {
		t.Fatalf("a missing key is not said: %q", tt.Texts())
	}

	// The zip is there: asked, not replaced by default.
	if !tt.DropFiles(500, 400, zipPath+".age") {
		t.Fatal("the page does not take dropped files")
	}
	tt.Frame()
	if !tt.HasText("文件已经存在") {
		t.Fatalf("not asked about the zip there: %q", tt.Texts())
	}
	if err := tt.Click("不覆盖"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("没有覆盖：hermes.zip 已经存在") || asked != 0 {
		t.Fatalf("after not replacing: %q, key asked %d", tt.Texts(), asked)
	}

	// Gone, it is decrypted with the key asked for, which is kept.
	os.Remove(zipPath)
	tt.DropFiles(500, 400, zipPath+".age")
	tt.Frame()
	if asked != 1 || c.KeyFile() != key || !tt.HasText("用完请删除") || !tt.HasText("zip 校验通过：4 个文件，最外层有 .env、skills/、state.db") {
		t.Fatalf("decrypting: %q, key asked %d", tt.Texts(), asked)
	}
	if err := tt.Click("删除解出的文件"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, err := os.Stat(zipPath); !errors.Is(err, os.ErrNotExist) || !tt.HasText("已删除 "+zipPath) {
		t.Fatalf("not deleted: %v, %q", err, tt.Texts())
	}

	// A password: needed, and twice alike for encrypting.
	c.data.Mode = ModePassword
	c.secret.workFactor = 10
	tt.Frame()
	notes := filepath.Join(dir, "notes.txt")
	os.WriteFile(notes, []byte("x"), 0o644)
	tt.DropFiles(500, 400, notes)
	tt.Frame()
	if !tt.HasText("请先填密码") || !tt.HasText("处理刚才的 1 个文件") {
		t.Fatalf("no password: %q", tt.Texts())
	}
	c.ui.password, c.ui.confirm = "a", "b"
	tt.DropFiles(500, 400, notes)
	tt.Frame()
	if !tt.HasText("两次填的密码不一样") {
		t.Fatalf("passwords differing: %q", tt.Texts())
	}
	c.ui.confirm = "a"
	// The files handed over wait for the password: tried again, they go.
	if err := tt.Click("处理刚才的 1 个文件"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("加密成功：" + notes + ".age（") {
		t.Fatalf("encrypting with a password: %q", tt.Texts())
	}
	c.ui.password = "wrong"
	os.Remove(notes)
	tt.DropFiles(500, 400, notes+".age")
	tt.Frame()
	if !tt.HasText("解密失败：密码不对") {
		t.Fatalf("a wrong password: %q", tt.Texts())
	}
	if got := left(t, dir); !slices.Equal(got, []string{"hermes.zip.age", "notes.txt.age"}) {
		t.Fatalf("left %q", got)
	}

	// The context menu's entry is there until turned off, which is kept.
	if !c.MenuWanted() {
		t.Fatal("the context menu is off at first")
	}
	if err := tt.Click("右键菜单"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if c.MenuWanted() || !slices.Equal(menu, []bool{false}) {
		t.Fatalf("turned off: wanted %v, set %v", c.MenuWanted(), menu)
	}
	if again := New(c.store, Options{}); again.MenuWanted() {
		t.Fatal("turning the menu off is not kept")
	}
}

// TestCommandLine reads the files the context menu hands the app, and the
// command it runs.
func TestCommandLine(t *testing.T) {
	if got := FilesIn([]string{"--hidden", Flag, `D:\a b\x.zip.age`}); !slices.Equal(got, []string{`D:\a b\x.zip.age`}) {
		t.Errorf("files %q", got)
	}
	if got := FilesIn([]string{"--hidden"}); got != nil {
		t.Errorf("files without the flag %q", got)
	}
	if got := MenuCommand(`C:\Program Files\Atelier\Atelier.exe`); got != `"C:\Program Files\Atelier\Atelier.exe" --crypt "%1"` {
		t.Errorf("command %s", got)
	}
}
