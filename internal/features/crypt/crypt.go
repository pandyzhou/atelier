// Package crypt encrypts and decrypts files with age (filippo.io/age, the
// official implementation): with a key, post-quantum (ML-KEM-768 + X25519)
// or classic, or with a password. A file ending in .age is decrypted beside
// itself without the suffix; any other file is encrypted beside itself with
// it. Nothing is ever written where it would replace a file unless asked,
// and nothing half written is left behind.
//
// Keys are only read: never copied, logged or written anywhere.
package crypt

import (
	"archive/zip"
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"filippo.io/age"
	"filippo.io/age/armor"
)

// Suffix ends the name of every encrypted file.
const Suffix = ".age"

// Operation is what is done to a file.
type Operation int

const (
	Encrypt Operation = iota
	Decrypt
)

// OperationOf is what a file asks for: decrypting when its name ends in
// .age, encrypting otherwise.
func OperationOf(path string) Operation {
	if strings.EqualFold(filepath.Ext(path), Suffix) {
		return Decrypt
	}
	return Encrypt
}

// Output is where the result of the operation on path goes: beside it, with
// .age taken off or put on.
func Output(path string) string {
	if OperationOf(path) == Decrypt {
		return path[:len(path)-len(Suffix)]
	}
	return path + Suffix
}

// Secret is what a file is encrypted to or decrypted with: a key file, with
// recipients besides its own public key, or a password.
type Secret struct {
	// KeyFile is the path of an age identity file. When Password is ""
	// the key is used.
	KeyFile string
	// Recipients are public keys ("age1pq1…", "age1…"), one a line, a file
	// is encrypted to as well as KeyFile's. With some, KeyFile may be
	// missing for encrypting.
	Recipients string
	// Password is used instead of a key when it is not "".
	Password string
	// workFactor is scrypt's log₂ N for encrypting, 0 for age's own:
	// lower in tests, which have no second to wait.
	workFactor int
}

// Problems said in words a person reads. Each is an error of its own so the
// page and tests can tell them apart.
var (
	ErrExists       = errors.New("目标文件已经存在")
	ErrNoKey        = errors.New("找不到私钥文件")
	ErrBadKey       = errors.New("这个文件不是 age 私钥")
	ErrBadRecipient = errors.New("公钥格式不对：应以 age1pq1 或 age1 开头")
	ErrWrongKey     = errors.New("这个文件不是用这把钥匙加密的")
	ErrWrongPass    = errors.New("密码不对")
	ErrNeedsPass    = errors.New("这个文件是用密码加密的，请换成密码方式")
	ErrNeedsKey     = errors.New("这个文件是用密钥加密的，请换成密钥方式")
	ErrNotAge       = errors.New("这不是 age 加密的文件")
	ErrDamaged      = errors.New("文件损坏或下载不完整，请重新下载")
)

// Zip is what was found checking a zip archive that came out of decrypting.
type Zip struct {
	// OK is whether every file in it read back with its CRC right; Problem
	// says why not.
	OK      bool
	Problem string
	// Files is how many files it holds, and Top the names at its top
	// level, folders ending in "/", sorted.
	Files int
	Top   []string
}

// Result is a file done.
type Result struct {
	Operation Operation
	Source    string
	Output    string
	Size      int64 // of Output
	// Zip is the check of a .zip that was decrypted; nil for anything else.
	Zip *Zip
}

// Run encrypts or decrypts path, as its name asks, writing beside it. An
// output already there is replaced only when overwrite is set; otherwise
// Run returns ErrExists and touches nothing.
func Run(path string, s Secret, overwrite bool) (Result, error) {
	op, out := OperationOf(path), Output(path)
	r := Result{Operation: op, Source: path, Output: out}
	if !overwrite {
		if _, err := os.Lstat(out); err == nil {
			return r, ErrExists
		}
	}
	var err error
	if op == Decrypt {
		err = decrypt(path, out, s)
	} else {
		err = encrypt(path, out, s)
	}
	if err != nil {
		return r, err
	}
	if info, err := os.Stat(out); err == nil {
		r.Size = info.Size()
	}
	if op == Decrypt && strings.EqualFold(filepath.Ext(out), ".zip") {
		r.Zip = checkZip(out)
	}
	return r, nil
}

// identities reads the key file. Its contents stay in memory only.
func identities(path string) ([]age.Identity, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || path == "" {
			return nil, ErrNoKey
		}
		return nil, fmt.Errorf("读不了私钥文件：%w", err)
	}
	defer clear(data)
	ids, err := age.ParseIdentities(bytes.NewReader(data))
	if err != nil {
		return nil, ErrBadKey
	}
	return ids, nil
}

// recipients are who a file is encrypted to: the password, or the key's
// own public key and those given.
func recipients(s Secret) ([]age.Recipient, error) {
	if s.Password != "" {
		r, err := age.NewScryptRecipient(s.Password)
		if err != nil {
			return nil, err
		}
		if s.workFactor > 0 {
			r.SetWorkFactor(s.workFactor)
		}
		return []age.Recipient{r}, nil
	}
	var list []age.Recipient
	if text := strings.TrimSpace(s.Recipients); text != "" {
		for line := range strings.Lines(text) {
			line = strings.TrimSpace(line)
			var r age.Recipient
			var err error
			switch {
			case line == "" || strings.HasPrefix(line, "#"):
				continue
			case strings.HasPrefix(line, "age1pq1"):
				r, err = age.ParseHybridRecipient(line)
			default:
				r, err = age.ParseX25519Recipient(line)
			}
			if err != nil {
				return nil, ErrBadRecipient
			}
			list = append(list, r)
		}
	}
	ids, err := identities(s.KeyFile)
	if errors.Is(err, ErrNoKey) && len(list) > 0 {
		return list, nil // encrypted to the others only
	}
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		switch id := id.(type) {
		case *age.HybridIdentity:
			list = append(list, id.Recipient())
		case *age.X25519Identity:
			list = append(list, id.Recipient())
		}
	}
	if len(list) == 0 {
		return nil, ErrBadKey
	}
	return list, nil
}

// PublicKey is the public key of the key file, to give to whoever encrypts
// files for it. Only the public part is returned.
func PublicKey(keyFile string) (string, error) {
	ids, err := identities(keyFile)
	if err != nil {
		return "", err
	}
	for _, id := range ids {
		switch id := id.(type) {
		case *age.HybridIdentity:
			return id.Recipient().String(), nil
		case *age.X25519Identity:
			return id.Recipient().String(), nil
		}
	}
	return "", ErrBadKey
}

func encrypt(path, out string, s Secret) error {
	list, err := recipients(s)
	if err != nil {
		return err
	}
	src, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("打不开文件：%w", err)
	}
	defer src.Close()
	return writeBeside(out, func(dst io.Writer) error {
		w, err := age.Encrypt(dst, list...)
		if err != nil {
			return err
		}
		if _, err := io.Copy(w, src); err != nil {
			return fmt.Errorf("读文件失败：%w", err)
		}
		return w.Close()
	})
}

func decrypt(path, out string, s Secret) error {
	var ids []age.Identity
	if s.Password != "" {
		id, err := age.NewScryptIdentity(s.Password)
		if err != nil {
			return err
		}
		ids = []age.Identity{id}
	} else {
		var err error
		if ids, err = identities(s.KeyFile); err != nil {
			return err
		}
	}
	src, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("打不开文件：%w", err)
	}
	defer src.Close()
	in := bufio.NewReader(src)
	var from io.Reader = in
	start, _ := in.Peek(64)
	switch {
	case bytes.HasPrefix(bytes.TrimLeft(start, " \t\r\n"), []byte(armor.Header)):
		from = armor.NewReader(in)
	case !bytes.HasPrefix(start, []byte("age-encryption.org/")):
		return ErrNotAge
	}
	plain, err := age.Decrypt(from, ids...)
	if err != nil {
		return decryptProblem(err, s.Password != "")
	}
	return writeBeside(out, func(dst io.Writer) error {
		if _, err := io.Copy(dst, plain); err != nil {
			if _, disk := errors.AsType[*os.PathError](err); disk {
				return err // the disk, not the file
			}
			return ErrDamaged
		}
		return nil
	})
}

// decryptProblem says why a file's header would not open.
func decryptProblem(err error, password bool) error {
	var none *age.NoIdentityMatchError
	if !errors.As(err, &none) {
		return ErrDamaged
	}
	scrypt := slices.Contains(none.StanzaTypes, "scrypt")
	switch {
	case password && !scrypt:
		return ErrNeedsKey
	case password:
		return ErrWrongPass
	case scrypt:
		return ErrNeedsPass
	default:
		return ErrWrongKey
	}
}

// writeBeside writes out through a temporary file in its folder, which
// takes its name only once all is written; on any failure the temporary file
// goes and out is as it was.
func writeBeside(out string, write func(io.Writer) error) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(out), ".atelier-*.part")
	if err != nil {
		return fmt.Errorf("没法在这个文件夹里写文件：%w", err)
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	w := bufio.NewWriterSize(tmp, 1<<20)
	if err = write(w); err != nil {
		return err
	}
	if err = w.Flush(); err != nil {
		return fmt.Errorf("写文件失败：%w", err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("写文件失败：%w", err)
	}
	if err = os.Rename(tmp.Name(), out); err != nil {
		return fmt.Errorf("没法保存成 %s：%w", filepath.Base(out), err)
	}
	return nil
}

// checkZip reads every file in the archive, which checks each one's CRC.
func checkZip(path string) *Zip {
	z := &Zip{}
	r, err := zip.OpenReader(path)
	if err != nil {
		z.Problem = "不是完整的 zip 文件"
		return z
	}
	defer r.Close()
	top := map[string]bool{}
	for _, f := range r.File {
		name := strings.TrimPrefix(strings.ReplaceAll(f.Name, "\\", "/"), "/")
		if first, _, nested := strings.Cut(name, "/"); nested {
			top[first+"/"] = true
		} else if name != "" {
			top[name] = true
		}
		if f.FileInfo().IsDir() {
			continue
		}
		z.Files++
		rc, err := f.Open()
		if err == nil {
			_, err = io.Copy(io.Discard, rc)
			rc.Close()
		}
		if err != nil {
			z.Problem = fmt.Sprintf("%s 校验失败", name)
			return z
		}
	}
	for name := range top {
		z.Top = append(z.Top, name)
	}
	slices.Sort(z.Top)
	z.OK = true
	return z
}

// Size says how large n bytes are.
func Size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d 字节", n)
}
