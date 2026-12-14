package task

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"regexp"

	"go.yaml.in/yaml/v3"
)

// ConfigFile is the path, from the repository root, of the file a tracked
// repository states its conventions in.
const ConfigFile = ".pitmaster.yml"

// ErrNoConfig reports a repository whose tree holds no ConfigFile. pitmaster
// knows nothing about a repository that has not said where its definitions
// live, so this is a refusal and not an empty load.
var ErrNoConfig = errors.New("the repository has no " + ConfigFile)

// Config is a tracked repository's conventions: where its task definitions
// live, where their acceptance criteria live, and which dialect reads a
// dependency declaration.
//
// Nothing here is pitmaster's default. The first consumer's plan layout, its
// field label and its id spelling are all answers this file supplies, so a
// second repository is a second config rather than a change to the tool.
type Config struct {
	// PlanGlobs are path.Match patterns, relative to the repository root,
	// naming the files definitions are read from.
	PlanGlobs []string `yaml:"plans"`

	// CriteriaDir is the directory holding one criteria file per task, named
	// for the task's id. Empty means the repository keeps no criteria files.
	CriteriaDir string `yaml:"criteria"`

	// NonTaskFile is the reviewed record of the merges after the adoption
	// boundary that were not task work, as a path from the repository root.
	// Empty means the repository records none, as an empty CriteriaDir means
	// it keeps no criteria files.
	//
	// It is named here rather than given to reconcile as a flag because the
	// record has to be the repository's own, read at the ref: that is the
	// whole of what makes a row count only once somebody has reviewed it
	// (reviewed.go, LoadNonTask).
	NonTaskFile string `yaml:"nontask"`

	Grammar GrammarConfig `yaml:"grammar"`
}

// GrammarConfig names the dialect that reads a dependency declaration, and
// gives it the two things that differ between repositories using the same
// dialect: the field a declaration lives in, and how a task id is spelled.
type GrammarConfig struct {
	// Name selects the dialect. GrammarMarkdownBoldField is the only one
	// implemented.
	Name string `yaml:"name"`

	// Field is the field's label, as written, colon included -- the first
	// consumer's is "Depends on:".
	Field string `yaml:"field"`

	// ID is a regexp a task id matches in full. It must spell every id the
	// repository uses: a heading whose id it cannot spell is not read as a
	// definition at all.
	ID string `yaml:"id"`
}

// LoadConfig reads a tracked repository's config out of ref.
//
// It is read from the ref for the same reason definitions are: a config read
// from the working tree would describe a tree that is not the one being
// reasoned about. See gitread.go.
func LoadConfig(repo, ref string) (Config, error) {
	data, err := readBlob(repo, ref, ConfigFile)
	switch {
	case errors.Is(err, ErrNotInTree):
		return Config{}, fmt.Errorf("%w at %s", ErrNoConfig, ref)
	case err != nil:
		return Config{}, fmt.Errorf("reading %s: %w", ConfigFile, err)
	}

	// An unknown key is refused rather than ignored. A misspelled key would
	// otherwise leave its field at the zero value, and the failure that
	// produces -- a load that finds no definitions and therefore reports
	// nothing wrong -- reads as success.
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("parsing %s at %s: %w", ConfigFile, ref, err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("%s at %s: %w", ConfigFile, ref, err)
	}
	return cfg, nil
}

// Validate refuses a config that cannot load anything, at the point where the
// message can still say which field is at fault.
func (c Config) Validate() error {
	if len(c.PlanGlobs) == 0 {
		return errors.New("plans names no file to read definitions from")
	}
	for _, glob := range c.PlanGlobs {
		// path.Match reports a malformed pattern as an error here and as "no
		// match" at load time, so it is checked where it can still be said
		// out loud rather than read as a directory holding no definitions.
		if _, err := path.Match(glob, ""); err != nil {
			return fmt.Errorf("plans pattern %q: %w", glob, err)
		}
	}
	if c.NonTaskFile != "" {
		// Checked here for the reason the glob above is: a path git cannot read
		// out of a tree reads at load time as a repository that holds no such
		// file, and the refusal for THAT is the one that would then be
		// reported (reviewed.go, LoadNonTask).
		if err := treePath("nontask", c.NonTaskFile); err != nil {
			return err
		}
	}
	_, err := NewGrammar(c.Grammar)
	return err
}

// GrammarMarkdownBoldField reads definitions as Markdown headings whose
// fields are bold-labeled list items. It is the only dialect implemented.
const GrammarMarkdownBoldField = "markdown-bold-field"

// grammars is every dialect this binary implements, by the name a config
// gives. A second dialect is an entry here and a file beside markdown.go;
// nothing in LoadDefs names a dialect.
var grammars = map[string]func(GrammarConfig) (Grammar, error){
	GrammarMarkdownBoldField: newMarkdownBoldField,
}

// NewGrammar builds the dialect cfg names.
func NewGrammar(cfg GrammarConfig) (Grammar, error) {
	build, ok := grammars[cfg.Name]
	if !ok {
		return nil, fmt.Errorf("grammar.name %q is not a dialect this binary implements; it knows %q",
			cfg.Name, GrammarMarkdownBoldField)
	}
	return build(cfg)
}

// idPattern compiles the two forms of the id regexp a dialect needs: one that
// must match a whole string, and one that finds an id inside prose.
func idPattern(expr string) (exact, find *regexp.Regexp, err error) {
	if expr == "" {
		return nil, nil, errors.New("grammar.id names no pattern for a task id")
	}
	exact, err = regexp.Compile(`\A(?:` + expr + `)\z`)
	if err != nil {
		return nil, nil, fmt.Errorf("grammar.id %q does not compile: %w", expr, err)
	}
	find, err = regexp.Compile(`\b(?:` + expr + `)\b`)
	if err != nil {
		return nil, nil, fmt.Errorf("grammar.id %q does not compile: %w", expr, err)
	}
	return exact, find, nil
}
