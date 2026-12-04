package crypt

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/pandyzhou/mallow"
)

// viewState is what the page holds besides the jobs.
type viewState struct {
	// password and confirm are the password typed, twice; never saved.
	password, confirm string
	// problem is why the files given last could not start.
	problem string
	// over is whether files are being dragged over the page.
	over bool
	// asking is whether the dialog about replacing a file shows.
	asking bool
	// pending are the files given last that wait for a password, or for
	// the files under way, to be tried again.
	pending []string
	// menuProblem is why the context menu could not be changed.
	menuProblem string
}

// View builds the page: how files are locked (a key or a password), the
// place to drop files on, and the files done.
func (c *Crypt) View(x *ui.Context) {
	ui.Row(x).Fill().Padding(0, 28, 0, 16).AlignItems(ui.Stretch).Children(func() {
		page := mallow.Card(x, mallow.Medium).Grow(1).MinWidth(0).Gap(18).Padding(24, 28, 20, 28)
		// Files dropped anywhere on the page are done at once.
		if files := page.DroppedFiles(); len(files) > 0 {
			c.add(files)
		}
		c.ui.over = page.FileDragOver()
		page.Children(func() {
			c.heading(x)
			c.lock(x)
			c.dropArea(x)
			c.list(x)
		})
	})
	c.replaceDialog(x)
}

func (c *Crypt) add(files []string) {
	c.ui.problem, c.ui.pending = "", nil
	if err := c.Add(files...); err != nil {
		c.ui.problem = err.Error()
		if errors.Is(err, errNoPassword) || errors.Is(err, errMismatch) || errors.Is(err, errBusy) {
			c.ui.pending = files
		}
	}
}

func (c *Crypt) heading(x *ui.Context) {
	ui.Column(x).Shrink(0).Gap(6).Children(func() {
		ui.Text(x, "文件加密").FontSize(28).FontWeight(600).TextColor(mallow.Text).SingleLine()
		ui.Text(x, "用 age 加密和解密文件，支持抗量子密钥。私钥只读取，不复制、不上传；全程不联网。").FontSize(14).TextColor(mallow.Muted)
	})
}

// lock is the choice of a key or a password, and what goes with it.
func (c *Crypt) lock(x *ui.Context) {
	ui.Column(x).Shrink(0).Gap(12).Children(func() {
		ui.Row(x).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Box(x).Width(260).Children(func() {
				if mallow.Segmented(x, "加密方式", &c.data.Mode, []mallow.Option{{Value: ModeKey, Label: "密钥"}, {Value: ModePassword, Label: "密码"}}) {
					c.ui.problem = ""
					c.save()
				}
			})
		})
		if c.data.Mode == ModePassword {
			ui.Row(x).Gap(16).Children(func() {
				mallow.TextInput(x, &c.ui.password).Password().Placeholder("密码").Label("密码").Grow(1).Basis(0).MinWidth(0)
				mallow.TextInput(x, &c.ui.confirm).Password().Placeholder("再填一遍（加密时需要）").Label("确认密码").Grow(1).Basis(0).MinWidth(0)
			})
			ui.Text(x, "密码不会保存。忘了密码，用它加密的文件就再也解不开了。").FontSize(12).TextColor(mallow.Muted)
			return
		}
		key := c.KeyFile()
		ui.Row(x).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Column(x).Grow(1).MinWidth(0).Gap(2).Children(func() {
				mallow.Label(x, "私钥文件")
				ui.Text(x, key).FontSize(13).TextColor(mallow.Text).SingleLine()
				if !keyThere(key) {
					ui.Text(x, "找不到这个私钥文件，请选一个").FontSize(12).TextColor(mallow.Danger)
				}
			})
			if mallow.Button(x, "选择私钥").Clicked() && c.opts.PickKey != nil {
				pick := c.opts.PickKey
				c.opts.Background(func() func() {
					chosen := pick()
					return func() {
						if chosen != "" {
							c.SetKeyFile(chosen)
						}
					}
				})
			}
		})
		if mallow.TextInput(x, &c.data.Recipients).Placeholder("也加密给别人：粘贴对方的公钥（age1pq1… 或 age1…），一行一个；不填就只有这把私钥能解开").Label("其他公钥").Changed() {
			c.save()
		}
	})
}

// dropArea is where files are dropped, or chosen from.
func (c *Crypt) dropArea(x *ui.Context) {
	area := ui.Column(x).Shrink(0).Padding(22).Gap(10).AlignItems(ui.Center)
	// A well this large takes RecessedWide; rounded as a card's inside, not
	// as controls, which some looks round fully.
	mallow.RecessedWide(area, 3, 20)
	if c.ui.over {
		area.Border(2, mallow.Accent)
	}
	area.Children(func() {
		ui.Text(x, "把文件拖到这里").FontSize(16).FontWeight(500).TextColor(mallow.Text)
		ui.Text(x, "以 .age 结尾的会解密，其他文件会加密；结果放在原文件旁边，已有同名文件时先问你").FontSize(12).TextColor(mallow.Muted).TextAlign(ui.Center)
		if mallow.PrimaryButton(x, "选择文件").Clicked() && c.opts.PickFiles != nil {
			pick := c.opts.PickFiles
			c.opts.Background(func() func() {
				files := pick()
				return func() {
					if len(files) > 0 {
						c.add(files)
					}
				}
			})
		}
		if c.ui.problem != "" {
			ui.Text(x, c.ui.problem).FontSize(13).TextColor(mallow.Danger)
		}
		if n := len(c.ui.pending); n > 0 && mallow.Button(x, fmt.Sprintf("处理刚才的 %d 个文件", n)).Clicked() {
			c.add(c.ui.pending)
		}
	})
	c.menuRow(x)
}

// menuRow turns the entry of .age files' context menu on and off.
func (c *Crypt) menuRow(x *ui.Context) {
	if c.opts.Menu == nil {
		return
	}
	ui.Row(x).Shrink(0).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Column(x).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(x, "资源管理器右键菜单").FontSize(14).TextColor(mallow.Text)
			note := "右键 .age 文件，点「" + MenuLabel + "」就会在这里解密；只写当前用户的注册表"
			ui.Text(x, note).FontSize(12).TextColor(mallow.Muted)
			if c.ui.menuProblem != "" {
				ui.Text(x, c.ui.menuProblem).FontSize(12).TextColor(mallow.Danger)
			}
		})
		on := c.MenuWanted()
		if mallow.Switch(x.Key("menu"), &on, "").Label("右键菜单").Changed() {
			c.ui.menuProblem = ""
			if err := c.SetMenuWanted(on); err != nil {
				c.ui.menuProblem = "没有改成：" + err.Error()
			}
		}
	})
}

// list is the files added, the latest first.
func (c *Crypt) list(x *ui.Context) {
	if len(c.jobs) == 0 {
		return
	}
	ui.Row(x).Shrink(0).AlignItems(ui.Center).Children(func() {
		mallow.Label(x, "处理过的文件").Grow(1)
		if !c.busy() && mallow.Button(x, "清空列表").Clicked() {
			c.Clear()
		}
	})
	ui.Scroll(x).Label("处理过的文件").Grow(1).MinHeight(0).Gap(8).Children(func() {
		for i, j := range slices.Backward(c.jobs) {
			c.row(x.Key(i), j)
		}
	})
}

func (c *Crypt) row(x *ui.Context, j *Job) {
	verb := "加密"
	if j.Op == Decrypt {
		verb = "解密"
	}
	ui.Column(x).Padding(10, 14).Gap(4).Radius(mallow.RadiusSmall).Background(mallow.Text.Alpha(0.04)).Children(func() {
		ui.Row(x).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(x, verb).FontSize(12).FontWeight(600).TextColor(mallow.Accent).Shrink(0)
			ui.Text(x, filepath.Base(j.Source)).FontSize(14).TextColor(mallow.Text).SingleLine().Grow(1).MinWidth(0)
			switch j.State {
			case Working:
				ui.Text(x, "正在"+verb+"…").FontSize(12).TextColor(mallow.Muted).Shrink(0)
			case Waiting:
				ui.Text(x, "等你决定是否覆盖").FontSize(12).TextColor(mallow.Muted).Shrink(0)
			case Done:
				if !j.Deleted && c.opts.Reveal != nil && mallow.Button(x, "打开所在文件夹").Clicked() {
					c.opts.Reveal(j.Output)
				}
				if j.Op == Decrypt && !j.Deleted && mallow.Button(x, "删除解出的文件").Clicked() {
					if err := c.Delete(j); err != nil {
						j.Problem = "没有删掉：" + err.Error()
					}
				}
			}
		})
		switch j.State {
		case Done:
			if j.Deleted {
				ui.Text(x, "已删除 "+j.Output).FontSize(12).TextColor(mallow.Muted)
				break
			}
			ui.Text(x, fmt.Sprintf("%s成功：%s（%s）", verb, j.Output, Size(j.Result.Size))).FontSize(12).TextColor(mallow.Success)
			if z := j.Result.Zip; z != nil {
				if z.OK {
					note := fmt.Sprintf("zip 校验通过：%d 个文件", z.Files)
					if len(z.Top) > 0 {
						top := z.Top
						if len(top) > 8 {
							top = append(top[:8:8], "…")
						}
						note += "，最外层有 " + strings.Join(top, "、")
					}
					ui.Text(x, note).FontSize(12).TextColor(mallow.Success)
				} else {
					ui.Text(x, "解密成功，但 zip 校验没通过："+z.Problem+"。原文件可能在加密前就坏了").FontSize(12).TextColor(mallow.Danger)
				}
			}
			if j.Op == Decrypt {
				ui.Text(x, "解出的文件可能含有密钥（如 .env、auth.json），用完请删除").FontSize(12).TextColor(mallow.Danger)
			}
			if j.Problem != "" {
				ui.Text(x, j.Problem).FontSize(12).TextColor(mallow.Danger)
			}
		case Failed:
			ui.Text(x, verb+"失败："+j.Problem).FontSize(12).TextColor(mallow.Danger)
		case Skipped:
			ui.Text(x, j.Problem).FontSize(12).TextColor(mallow.Muted)
		}
	})
}

// replaceDialog asks about each file whose output is already there; not
// replacing is the default.
func (c *Crypt) replaceDialog(x *ui.Context) {
	j := c.Asking()
	c.ui.asking = j != nil
	if j == nil {
		return
	}
	open := true
	mallow.Dialog(x, &open, mallow.DialogOptions{Title: "文件已经存在", Width: 460}, func() {
		ui.Text(x, j.Output).FontSize(13).TextColor(mallow.Text)
		ui.Text(x, "已经有这个文件了。覆盖的话，原来的文件会被替换掉。").FontSize(13).TextColor(mallow.Muted)
		ui.Row(x).Gap(12).Justify(ui.End).Children(func() {
			if mallow.Button(x, "覆盖").Clicked() {
				c.Answer(j, true)
			}
			if mallow.PrimaryButton(x, "不覆盖").Clicked() {
				c.Answer(j, false)
			}
		})
	})
	if !open && j.State == Waiting {
		c.Answer(j, false) // shut without an answer: keep the file there
	}
}
