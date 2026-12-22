package sessions

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
)

// A chat about an issue can work in the issue's own branch, which GitHub makes
// and lists under the issue: from the form that starts the chat, or later from
// the chat's heading.

// wantsBranch says the chat is about an issue and not in a branch for it.
func (c *chat) wantsBranch() bool {
	return c.p.app == nil && !c.s.Missing && c.s.Branch != "" && backend.IssueBranch(c.s.IssueURL) != "" &&
		!backend.OnIssueBranch(c.s.Branch, c.s.IssueURL)
}

// askBranch makes the issue's branch once the user agrees.
func (c *chat) askBranch() {
	name := backend.IssueBranch(c.s.IssueURL)
	about := func(text string) *widget.Label {
		l := widget.NewLabel(text)
		l.Wrapping = fyne.TextWrapWord
		return l
	}
	what := about(name)
	what.TextStyle.Bold = true
	body := container.NewVBox(what,
		about("It is made on GitHub from "+c.s.Branch+" and listed under the issue. This chat's folder moves onto it, with its uncommitted changes. Nothing is pushed."),
		muted(caption(c.s.Dir, true)))
	var popup *widget.PopUp
	popup = c.p.ui.ShowConfirmation("Create the issue's branch?", body, shell.DialogButtons(
		widget.NewButton("Cancel", func() { shell.ClosePopUp(popup) }),
		shell.GitHubButton(widget.NewButton("Create branch", func() {
			shell.ClosePopUp(popup)
			c.makeBranch(name)
		}))))
}

func (c *chat) makeBranch(name string) {
	dir, link := c.s.Dir, c.s.IssueURL
	c.setStatus("Creating " + name)
	var note string
	var failed, unlinked error
	c.p.ui.Async(func() error {
		if failed = backend.SwitchToIssueBranch(dir, name); failed == nil {
			note, unlinked = backend.LinkIssueBranch(dir, name, link)
		}
		return nil
	}, func() {
		if !c.working {
			c.setStatus("")
		}
		if failed != nil {
			c.note("The branch was not created: " + failed.Error())
			return
		}
		c.branch, c.s.Branch = name, name
		c.note(branchNote(name, note, unlinked))
		c.drawHead()
	})
}

// branchNote is what a chat says once its folder is on the issue's branch.
func branchNote(name, note string, unlinked error) string {
	switch {
	case unlinked != nil:
		return "On " + name + ", which is only on this computer: " + unlinked.Error()
	case note != "":
		return note
	}
	return "On " + name + ", linked to the issue on GitHub."
}
