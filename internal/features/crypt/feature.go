package crypt

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"

	"github.com/pandyzhou/atelier/internal/store"
)

// DefaultKeyFile is the key used until another is chosen: the one the
// Hermes backups are encrypted to.
const DefaultKeyFile = `D:\project\服务器运维\secrets\hermes-backup-age.key`

// Flag precedes the files the context menu's entry hands the app, and
// MenuLabel is the entry's name.
const (
	Flag      = "--crypt"
	MenuLabel = "用 Atelier 解密"
)

// FilesIn are the files a command line hands the page: those after Flag.
func FilesIn(args []string) []string {
	for i, a := range args {
		if a == Flag {
			return args[i+1:]
		}
	}
	return nil
}

// Modes of the page.
const (
	ModeKey      = "key"
	ModePassword = "password"
)

// Options are what the page needs from the shell.
type Options struct {
	// Background runs work off the UI's thread, then what it returns on it.
	Background func(work func() func())
	// PickFiles has the user choose files to encrypt or decrypt, and
	// PickKey a key file; both off the UI's thread, returning none when
	// none was chosen.
	PickFiles func() []string
	PickKey   func() string
	// Reveal shows a file in its folder.
	Reveal func(path string)
	// Menu puts the entry of .age files' context menu in Explorer, or
	// takes it away. Without it the page has no switch for it.
	Menu func(on bool) error
}

// data is what is saved: never a key, never a password; only where the key
// file is, and public keys.
type data struct {
	Mode       string `json:"mode,omitempty"`
	KeyFile    string `json:"keyFile,omitempty"`
	Recipients string `json:"recipients,omitempty"`
	// NoMenu is set once the context menu's entry was turned off; it is
	// there unless.
	NoMenu bool `json:"noMenu,omitempty"`
}

// Job is a file being, or that was, encrypted or decrypted.
type Job struct {
	Source string
	Output string
	Op     Operation
	State  State
	// Problem says why it failed or was skipped.
	Problem string
	Result  Result
	// Deleted is set once the output was deleted from the page.
	Deleted bool
}

// State is where a job is.
type State int

const (
	Waiting State = iota // asked whether to replace the output
	Working
	Done
	Failed
	Skipped
)

// Crypt is the feature.
type Crypt struct {
	store *store.Store
	opts  Options
	data  data
	jobs  []*Job
	ui    viewState
	// secret is the password or key of the jobs under way and waiting,
	// taken when they were added.
	secret Secret
}

// New loads where the key file was chosen from.
func New(s *store.Store, o Options) *Crypt {
	c := &Crypt{store: s, opts: o}
	if err := s.Load(c.ID(), &c.data); err != nil {
		log.Printf("crypt: load: %v", err)
	}
	if c.data.Mode == "" {
		c.data.Mode = ModeKey
	}
	return c
}

func (c *Crypt) ID() string    { return "crypt" }
func (c *Crypt) Title() string { return "加密" }

func (c *Crypt) save() {
	if err := c.store.Save(c.ID(), c.data); err != nil {
		log.Printf("crypt: save: %v", err)
	}
}

// KeyFile is the key used: the one chosen, else DefaultKeyFile.
func (c *Crypt) KeyFile() string {
	if c.data.KeyFile != "" {
		return c.data.KeyFile
	}
	return DefaultKeyFile
}

// SetKeyFile uses the key at path from now on.
func (c *Crypt) SetKeyFile(path string) {
	c.data.KeyFile = path
	c.save()
}

func keyThere(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// Jobs are the files added, the latest last.
func (c *Crypt) Jobs() []*Job { return c.jobs }

// Add encrypts or decrypts the files with what the page says: the key or
// the password. It says why not when it cannot start: no password, or two
// that differ for encrypting. Files whose output is already there wait to
// be asked about.
func (c *Crypt) Add(paths ...string) error {
	var files []string
	encrypting := false
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			files = append(files, p)
			encrypting = encrypting || OperationOf(p) == Encrypt
		}
	}
	if len(files) == 0 {
		return errors.New("没有可以处理的文件（文件夹请先打包成 zip）")
	}
	s := Secret{KeyFile: c.KeyFile(), Recipients: c.data.Recipients}
	if c.data.Mode == ModePassword {
		switch {
		case c.ui.password == "":
			return errNoPassword
		case encrypting && c.ui.password != c.ui.confirm:
			return errMismatch
		}
		s = Secret{Password: c.ui.password, workFactor: c.secret.workFactor}
	}
	if c.busy() && s != c.secret {
		return errBusy
	}
	c.secret = s
	var ready []*Job
	for _, p := range files {
		j := &Job{Source: p, Output: Output(p), Op: OperationOf(p)}
		c.jobs = append(c.jobs, j)
		if _, err := os.Lstat(j.Output); err == nil {
			j.State = Waiting
			continue
		}
		ready = append(ready, j)
	}
	c.start(ready, false)
	return nil
}

// Why files given cannot start yet; they are kept to try again.
var (
	errNoPassword = errors.New("请先填密码")
	errMismatch   = errors.New("两次填的密码不一样")
	errBusy       = errors.New("等手上的文件处理完再换密钥或密码")
)

// Open does the files a command line handed the app, as if dropped on the
// page.
func (c *Crypt) Open(files []string) { c.add(files) }

// MenuWanted is whether the context menu's entry should be there.
func (c *Crypt) MenuWanted() bool { return !c.data.NoMenu }

// SetMenuWanted puts the entry there or takes it away, and remembers which.
func (c *Crypt) SetMenuWanted(on bool) error {
	if c.opts.Menu == nil {
		return nil
	}
	if err := c.opts.Menu(on); err != nil {
		return err
	}
	c.data.NoMenu = !on
	c.save()
	return nil
}

// busy is whether a job is under way or waiting.
func (c *Crypt) busy() bool {
	for _, j := range c.jobs {
		if j.State == Working || j.State == Waiting {
			return true
		}
	}
	return false
}

// Asking is the first job waiting for whether to replace its output.
func (c *Crypt) Asking() *Job {
	for _, j := range c.jobs {
		if j.State == Waiting {
			return j
		}
	}
	return nil
}

// Answer replaces the output of the job asked about, or skips it.
func (c *Crypt) Answer(j *Job, replace bool) {
	if replace {
		c.start([]*Job{j}, true)
		return
	}
	j.State, j.Problem = Skipped, "没有覆盖："+filepath.Base(j.Output)+" 已经存在"
}

// start runs the jobs one after another off the UI's thread. A missing key
// is asked for once, in the system's dialog, before the first one.
func (c *Crypt) start(jobs []*Job, overwrite bool) {
	if len(jobs) == 0 {
		return
	}
	for _, j := range jobs {
		j.State = Working
	}
	s := c.secret
	c.opts.Background(func() func() {
		chosen := ""
		if s.Password == "" && !keyThere(s.KeyFile) && c.opts.PickKey != nil &&
			(jobs[0].Op == Decrypt || s.Recipients == "") {
			if chosen = c.opts.PickKey(); chosen != "" {
				s.KeyFile = chosen
			}
		}
		results := make([]Result, len(jobs))
		problems := make([]error, len(jobs))
		for i, j := range jobs {
			results[i], problems[i] = Run(j.Source, s, overwrite)
		}
		return func() {
			if chosen != "" {
				c.SetKeyFile(chosen)
				c.secret.KeyFile = chosen
			}
			for i, j := range jobs {
				j.Result = results[i]
				switch err := problems[i]; {
				case err == nil:
					j.State = Done
				case errors.Is(err, ErrExists):
					j.State = Waiting // appeared since; ask
				default:
					j.State, j.Problem = Failed, problem(err)
				}
			}
			if !c.busy() && c.data.Mode == ModePassword {
				c.secret = Secret{workFactor: c.secret.workFactor}
			}
		}
	})
}

// problem says what went wrong in a person's words.
func problem(err error) string {
	if errors.Is(err, ErrNoKey) {
		return "找不到私钥文件，点上面的“选择私钥”换一个"
	}
	return err.Error()
}

// Delete deletes the output of a job done, as one does with a decrypted
// backup that holds secrets once it served.
func (c *Crypt) Delete(j *Job) error {
	if err := os.Remove(j.Output); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	j.Deleted = true
	return nil
}

// Clear takes the jobs finished off the list.
func (c *Crypt) Clear() {
	c.jobs = slices.DeleteFunc(c.jobs, func(j *Job) bool { return j.State != Working && j.State != Waiting })
}
