package presets

import (
	"kool-dev/kool/core/automate"
	"kool-dev/kool/core/shell"
)

// FakeParser implements all fake behaviors for using parser in tests.
type FakeParser struct {
	CalledExists     bool
	CalledGetTags    bool
	CalledGetPresets bool
	CalledInstall    bool
	CalledCreate     bool
	CalledAdd        bool

	CalledPrepareExecutor []struct {
		Answers       automate.Answers
		NoInteraction bool
	}

	CalledSetUseDefaults []bool

	MockExists     bool
	MockGetTags    []string
	MockGetPresets map[string]string
	MockInstall    error
	MockCreate     error
	MockAdd        error
}

// Exists check if preset exists
func (f *FakeParser) Exists(preset string) (exists bool) {
	f.CalledExists = true
	exists = f.MockExists
	return
}

func (f *FakeParser) PrepareExecutor(sh shell.Shell, answers automate.Answers, noInteraction bool) {
	f.CalledPrepareExecutor = append(f.CalledPrepareExecutor, struct {
		Answers       automate.Answers
		NoInteraction bool
	}{answers, noInteraction})
}

// GetTags get all presets tags
func (f *FakeParser) GetTags() (languages []string) {
	f.CalledGetTags = true
	languages = f.MockGetTags
	return
}

// GetPresets get all presets names
func (f *FakeParser) GetPresets(tag string) (presets map[string]string) {
	f.CalledGetPresets = true
	presets = f.MockGetPresets
	return
}

// Install
func (f *FakeParser) Install(tag string) (err error) {
	f.CalledInstall = true
	err = f.MockInstall
	return
}

// Create
func (f *FakeParser) Create(tag string) (err error) {
	f.CalledCreate = true
	err = f.MockCreate
	return
}

// Add
func (f *FakeParser) Add(tag string, sh shell.Shell) (err error) {
	f.CalledAdd = true
	err = f.MockAdd
	return
}

// SetUseDefaults records whether defaults were asked for
func (f *FakeParser) SetUseDefaults(useDefaults bool) {
	f.CalledSetUseDefaults = append(f.CalledSetUseDefaults, useDefaults)
}
