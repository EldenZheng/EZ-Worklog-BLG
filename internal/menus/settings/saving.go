package settings

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"worklog/internal/shared/backend"
	"worklog/internal/shared/shell"
	"worklog/internal/shared/widgets"
)

// Settings has no Save button: a dropdown and a tick are saved as they change,
// and a text field once it is left.

// SavedField is a text field that saves itself once it is left, or on Enter in
// a one-line one. It does not save while it is typed in: half a name would be
// fetched from GitHub.
type SavedField struct {
	widget.Entry
	// Commit saves the text, or says under the field why it is not saved.
	Commit func()
	// view is the field with that line under it.
	view       fyne.CanvasObject
	committing bool
}

func newSavedField(text, placeholder string) *SavedField {
	f := &SavedField{}
	f.Wrapping = fyne.TextWrap(fyne.TextTruncateClip) // as widget.NewEntry has it
	f.ExtendBaseWidget(f)
	f.SetText(text)
	f.SetPlaceHolder(placeholder)
	f.OnSubmitted = func(string) { f.commit() }
	return f
}

// FocusLost comes too as the app's window is left, and before it closes: see
// SetCloseIntercept in main.go.
func (f *SavedField) FocusLost() {
	f.Entry.FocusLost()
	f.commit()
}

func (f *SavedField) commit() {
	if f.Commit == nil || f.committing {
		return // a popup that says what went wrong takes the focus from the field
	}
	f.committing = true
	defer func() { f.committing = false }()
	f.Commit()
}

// selfSaving is the page's settings, each saved by itself.
type selfSaving struct {
	ui *shell.UI
	// saved is told what the settings were, once a change to them is on disk.
	saved func(was backend.Config)
}

// save writes one change down. It returns what is wrong with it, if anything;
// one that changes nothing is neither written nor announced.
func (s *selfSaving) save(change func(*backend.Config) error) error {
	was := s.ui.Cfg
	cfg := was
	if err := change(&cfg); err != nil {
		return err
	}
	if reflect.DeepEqual(cfg, was) {
		return nil
	}
	cfg.DefaultMode = "subissue"
	if err := s.ui.Store.SaveConfig(cfg); err != nil {
		s.ui.Errf(err)
		return errors.New("the settings file could not be written")
	}
	s.ui.Cfg, s.ui.HasCfg = cfg, true
	s.saved(was)
	return nil
}

// line is a one-line field holding text. set puts what is typed, without the
// spaces around it, in the settings, or says what is wrong with it.
func (s *selfSaving) line(text, placeholder string, set func(c *backend.Config, text string) error) *SavedField {
	f := newSavedField(text, placeholder)
	note, say := warningLine()
	f.view = container.NewVBox(f, note)
	saved := text
	f.Commit = func() {
		if f.Text == saved {
			say(nil) // put back as it was
			return
		}
		typed := f.Text
		err := s.save(func(c *backend.Config) error { return set(c, strings.TrimSpace(typed)) })
		if err == nil {
			saved = typed
		}
		say(err)
	}
	return f
}

// lines is a field of several, rows of them in view.
func (s *selfSaving) lines(rows int, text, placeholder string, set func(c *backend.Config, text string) error) *SavedField {
	f := s.line(text, placeholder, set)
	f.MultiLine = true
	f.OnSubmitted = nil // Enter starts a new line
	f.SetMinRowsVisible(rows)
	return f
}

// warningLine is a line under a field that says what is wrong with it, and is
// not there while nothing is.
func warningLine() (fyne.CanvasObject, func(error)) {
	label := widget.NewLabel("")
	label.Wrapping = fyne.TextWrapWord
	label.SizeName = theme.SizeNameCaptionText
	view := container.NewThemeOverride(label,
		widgets.StatusHeaderTheme{Theme: theme.Current(), Ink: theme.Color(theme.ColorNameWarning)})
	view.Hide()
	return view, func(err error) {
		if err == nil {
			view.Hide()
			return
		}
		label.SetText("Not saved: " + err.Error())
		view.Show()
	}
}

// wholeNumber reads a number from least to most, and blank as blank.
func wholeNumber(text string, least, most, blank int, what string) (int, error) {
	if text == "" {
		return blank, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < least || n > most {
		return 0, errors.New(what)
	}
	return n, nil
}

// repoField reads owner/repo.
func repoField(field func(*backend.Config) *string) func(*backend.Config, string) error {
	return func(c *backend.Config, text string) error {
		if text != "" && !backend.ValidRepo(text) {
			return errors.New("enter owner/repo, or leave it blank")
		}
		*field(c) = text
		return nil
	}
}

func payField(field func(*backend.Config) *float64) func(*backend.Config, string) error {
	return func(c *backend.Config, text string) error {
		amount, err := backend.ParsePaySetting(text)
		if err == nil {
			*field(c) = amount
		}
		return err
	}
}

// shiftField reads the minutes of a weekday support shift.
func shiftField(field func(*backend.Config) *int) func(*backend.Config, string) error {
	return func(c *backend.Config, text string) error {
		n, err := wholeNumber(text, 1, 24*60, 0, "enter 1 to 1440 whole minutes")
		if err == nil && n == 0 {
			err = errors.New("enter 1 to 1440 whole minutes")
		}
		if err == nil {
			*field(c) = n
		}
		return err
	}
}

// projectLines checks that each of urls is a GitHub project, or a saved view.
func projectLines(urls []string) error {
	for i, line := range urls {
		if _, err := backend.ParseProjectRef(line); err != nil {
			return fmt.Errorf("line %d is not the URL of a GitHub project or of a saved view of one", i+1)
		}
	}
	return nil
}

// listed is what a field lists, one to a line or with any of seps between.
func listed(text, seps string) []string {
	var out []string
	for _, x := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' || strings.ContainsRune(seps, r) }) {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}
