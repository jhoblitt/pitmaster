package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Def is one task as the log defines it: the whole of what the task IS.
//
// Every field here is folded from events and written only by pitmaster's own
// verbs. Status is not among them -- it is the fold of the log and never a
// stored field (fold.go, Status).
//
// The YAML keys are the ones `add -f` reads and `show` writes, and they are
// the same in both directions.
type Def struct {
	// ID is unique and compared case-insensitively: `show t-9` finds `T-9`,
	// and a board may not hold both. The spelling here is the one the board
	// was given, and the one everything echoes back.
	ID string `json:"id" yaml:"id"`

	// Title is free text, capitals and all.
	Title string `json:"title,omitzero" yaml:"title,omitempty"`

	// Tags are `key: value` pairs with Kubernetes label semantics, any number
	// of them. A unit is one of these -- `unit: T` -- and not a field: in the
	// first consumer the unit was read from the name of the plan file somebody
	// filed the heading in, so which unit a task belonged to depended on where
	// it had been filed.
	Tags map[string]string `json:"tags,omitzero" yaml:"tags,omitempty"`

	// Dependencies are task ids, each of which must be done before this task
	// may start. A dependency is one task id and nothing else: an earlier
	// design carried a gate dimension and a release condition, and measured
	// across the first consumer's 446 dependencies, 425 used the default pair,
	// 21 used one variant and none used the other at all.
	//
	// They are held in the order the fold added them, once each, in the
	// spelling they were written with.
	Dependencies []string `json:"dependencies,omitzero" yaml:"dependencies,omitempty"`

	// Conflicts are the tasks this one may not be in progress beside. A conflict
	// is a fact about the pair, so each of the two definitions holds the other
	// whichever end it was declared on, in the order they were declared and in
	// the board's own spelling: half of them nobody wrote on this task.
	Conflicts []string `json:"conflicts,omitzero" yaml:"conflicts,omitempty"`

	// Priority is how much the task matters beside the others, higher being more,
	// and 0 where nobody has said. No gate reads it. It orders what `next` lists,
	// where a task also counts as whatever waits for it (next.go).
	Priority int64 `json:"priority,omitzero" yaml:"priority,omitempty"`

	// Criteria are the acceptance criteria: what finishing the task means.
	// Ordered, and each is named.
	Criteria []Criterion `json:"criteria,omitzero" yaml:"criteria,omitempty"`
}

// Criterion is one acceptance obligation.
//
// The name is what a result answers. A result that referred to a criterion by
// position would mean that inserting one silently renumbered every reference
// already recorded, and the records this tool replaces failed in exactly that
// shape: a reference whose meaning moved under it.
type Criterion struct {
	Name string `json:"name" yaml:"name"`

	Text string `json:"text" yaml:"text"`

	// Command is the check that settles the criterion where a command can. The
	// tool never runs it: a multi-minute build would queue behind whatever lock
	// the host uses and would run against a tree some other change may have
	// broken, so a close records a run that already happened. It is carried so
	// that the obligation says what would answer it.
	Command string `json:"command,omitzero" yaml:"command,omitempty"`
}

// ObligationKind is what CAN settle one acceptance criterion. It is a property
// of the criterion as the task DEFINES it, and says nothing about what actually
// answered it.
//
// The distinction it carries is the one a reader of `show` could not make at
// all: two answered criteria, one settled by a command somebody ran and one by
// somebody's own eye, read identically -- both `answered: true`, both against a
// tree -- and the only difference was a `command` key the definition put there,
// which a reader has to notice the ABSENCE of. A word on every criterion is what
// a reader and a caller read instead of an absence.
//
// What this is not is a report that the command ran. Nothing in a result says
// that, and nothing can: what a run would say sits in Result.Data, which the
// design declares free-form and uninterpreted, and which `show` does not emit.
// A key there -- `exit`, `tail`, `attest` -- is no more privileged than any
// other, and reading one would be inventing a distinction the tool cannot make:
// a file written by hand carries `attest` as easily as a runner does, and a
// wrapper that ran nothing can write `exit: 0`. A tree does not separate them
// either, a hand check against code legitimately naming one.
type ObligationKind string

const (
	// CommandObligation is a criterion whose definition names a command. A
	// command CAN settle it; whether one did is what the evidence says and
	// `history` prints, and this word is not a claim about that.
	CommandObligation ObligationKind = "command"

	// JudgmentObligation is a criterion whose definition names no command.
	// Nothing can ever demonstrate one: somebody's judgment is the only answer
	// it could have, which is why the acceptance model rests on a person reading
	// these before accepting.
	JudgmentObligation ObligationKind = "judgment"
)

// Obligation reports which kind of obligation the criterion is.
//
// It is derived from the definition and from nothing else, so the same
// criterion answers the same way before and after it is answered. Both
// renderings read it here rather than each asking whether Command is empty,
// because one fact spelled in two places is the drift this package refuses
// everywhere else.
func (c Criterion) Obligation() ObligationKind {
	if c.Command != "" {
		return CommandObligation
	}
	return JudgmentObligation
}

// Criterion reports the obligation of that name, and whether the task declares
// one. The comparison is exact: a criterion's name is written by the same hand
// that writes the result answering it, and a case-insensitive match here would
// make two criteria that differ only in case one obligation with two answers.
func (d Def) Criterion(name string) (Criterion, bool) {
	for _, c := range d.Criteria {
		if c.Name == name {
			return c, true
		}
	}
	return Criterion{}, false
}

// DependsOn reports whether the task holds a dependency on id. Ids compare
// case-insensitively, so a dependency written `v33` is the one on `V33`.
func (d Def) DependsOn(id string) bool {
	return slices.ContainsFunc(d.Dependencies, func(on string) bool { return SameID(on, id) })
}

// ConflictsWith reports whether the task and id may not be in progress
// together, compared as DependsOn compares.
func (d Def) ConflictsWith(id string) bool {
	return slices.ContainsFunc(d.Conflicts, func(with string) bool { return SameID(with, id) })
}

// clone copies a definition deeply, so that a Def handed to a caller shares no
// slice or map with the fold's accumulator. A caller that sorted the
// dependencies of a Def it was lent would reorder the board's own record of
// them.
func (d Def) clone() Def {
	out := d
	out.Tags = maps.Clone(d.Tags)
	out.Dependencies = slices.Clone(d.Dependencies)
	out.Conflicts = slices.Clone(d.Conflicts)
	out.Criteria = slices.Clone(d.Criteria)
	return out
}

// NormalizeID is the key one task id is compared under: the id folded to lower
// case.
//
// It is case-insensitivity and nothing else -- no trimming, no punctuation
// rules -- because a comparison that normalized more than case would make two
// ids somebody meant as two into one, and ValidID is what refuses the
// spellings that would need normalizing.
func NormalizeID(id string) string { return strings.ToLower(id) }

// SameID reports whether two spellings name one task.
func SameID(a, b string) bool { return NormalizeID(a) == NormalizeID(b) }

// refusalSep separates the parts of a refusal's name, and is therefore a
// character neither an id nor a criterion's name may hold: an override records
// a refusal by name and a later gate compares that name for equality, so an id
// carrying the separator would give one refusal two readings (gate.go,
// Refusal.Name).
const refusalSep = ":"

// ValidID refuses an id nothing downstream could handle.
//
// The rules are thin on purpose. Ids come from whoever is planning the work --
// `V32`, `BC-28d`, `WP-10` -- and pitmaster has no business spelling them; what
// it does have business refusing is an id that would break something it has
// promised. An id with a space in it cannot be typed as one argument, one with
// the refusal separator in it makes a refusal name ambiguous, and one that is
// not printable would forge a line of the board.
func ValidID(id string) error {
	switch {
	case id == "":
		return errors.New("a task id is required, and this one is empty")
	case strings.TrimSpace(id) != id:
		return fmt.Errorf("the task id %q is padded with whitespace, and an id is compared as written", id)
	case strings.Contains(id, refusalSep):
		return fmt.Errorf("the task id %q holds %q, which separates the parts of a refusal's name, so an override quoting one could not be read back",
			id, refusalSep)
	}
	for _, r := range id {
		if unicode.IsSpace(r) {
			return fmt.Errorf("the task id %q holds %q, which a shell splits rather than passing as one argument", id, r)
		}
	}
	return printable("task id", id)
}

// ValidActor refuses an actor nothing downstream could handle.
//
// An actor is provenance and free text -- a login, a session label, "pitmaster
// sync" -- so a space is fine and the rules are only what something
// downstream has promised. It may not carry the refusal separator, because a
// claim is refused as `claimed:<actor>` and an override records that name; and
// it may not carry a character a terminal acts on, because an actor
// is printed in a refusal, on the board and in a finding.
func ValidActor(actor string) error {
	if strings.TrimSpace(actor) != actor {
		return fmt.Errorf("the actor %q is padded with whitespace, and an actor is recorded as written", actor)
	}
	if strings.Contains(actor, refusalSep) {
		return fmt.Errorf("the actor %q holds %q, which separates the parts of a refusal's name, so an override quoting one could not be read back",
			actor, refusalSep)
	}
	return printable("actor", actor)
}

// printable refuses a value holding a character a terminal acts on rather than
// prints. It is the one rule every constrained field shares, and what makes
// "printable by construction" a fact the decoder guarantees rather than a hope
// a print site expresses (status.go, THE RULE).
func printable(subject, value string) error {
	for _, r := range value {
		if !unicode.IsPrint(r) {
			return fmt.Errorf("the %s %q holds %q, which a terminal acts on rather than printing", subject, value, r)
		}
	}
	return nil
}

// tagPartMax is the longest a tag's key name, its value, or one label of its
// prefix may be. It is Kubernetes' limit, which this borrows whole.
const tagPartMax = 63

// tagPrefixMax is the longest a tag key's optional DNS-subdomain prefix may be,
// again Kubernetes'.
const tagPrefixMax = 253

// ValidTag refuses a tag that does not read as `key: value` under Kubernetes
// label semantics.
//
// Those semantics are borrowed rather than invented for one reason: the people
// who will type these already know them, and a board that groups by `unit: T`
// is a label selector with a different name. The key may carry an optional
// DNS-subdomain prefix and a slash, its name and the value are at most 63
// characters of alphanumerics, dashes, underscores and dots, beginning and
// ending alphanumeric, and the value may also be empty.
func ValidTag(key, value string) error {
	name := key
	if prefix, rest, cut := strings.Cut(key, "/"); cut {
		if err := validTagPrefix(key, prefix); err != nil {
			return err
		}
		name = rest
	}
	if name == "" {
		return fmt.Errorf("the tag key %q names nothing: a key is a name, optionally behind a prefix and a slash", key)
	}
	if err := validTagPart("tag key", key, name); err != nil {
		return err
	}
	if value == "" {
		// An empty value is a tag that marks rather than measures, and
		// Kubernetes allows one. The key is what identifies a tag, so a
		// removal carries the key and an empty value too (event.go, Tag).
		return nil
	}
	return validTagPart("tag value", value, value)
}

// validTagPrefix checks the DNS-subdomain prefix of a tag key.
func validTagPrefix(key, prefix string) error {
	if prefix == "" {
		return fmt.Errorf("the tag key %q begins with a slash, so its prefix is empty", key)
	}
	if len(prefix) > tagPrefixMax {
		return fmt.Errorf("the prefix of the tag key %q is %d characters, and %d is the most", key, len(prefix), tagPrefixMax)
	}
	for label := range strings.SplitSeq(prefix, ".") {
		if label == "" {
			return fmt.Errorf("the prefix of the tag key %q holds an empty label", key)
		}
		if err := validTagPart("tag key prefix", key, label); err != nil {
			return err
		}
	}
	return nil
}

// validTagPart checks one name: a tag key's name, a tag value, or one label of
// a key's prefix. subject names what is being checked and whole is the string
// a message quotes, so that a reader is shown the tag they typed rather than
// the fragment this is looking at.
func validTagPart(subject, whole, part string) error {
	if len(part) > tagPartMax {
		return fmt.Errorf("the %s %q is %d characters, and %d is the most", subject, whole, len(part), tagPartMax)
	}
	for i, r := range part {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case (r == '-' || r == '_' || r == '.') && i > 0 && i < len(part)-1:
		default:
			return fmt.Errorf("the %s %q holds %q, and a name is alphanumerics, dashes, underscores and dots, beginning and ending alphanumeric",
				subject, whole, r)
		}
	}
	return nil
}

// ParsePriority reads a priority somebody wrote: a whole number in decimal, as
// `add` and `prioritize` take one on the command line and a file states one.
//
// Decimal alone, so that the same characters are the same number in both. YAML
// and Go each read `010` as eight, and neither reader expects it.
func ParsePriority(text string) (int64, error) {
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("the priority %s is not a whole number from %d to %d",
			Shown(text), int64(math.MinInt64), int64(math.MaxInt64))
	}
	return n, nil
}

// ValidateDef refuses a definition pitmaster could not hold, naming the field
// at fault.
//
// It is every rule about one definition in isolation. What it cannot see is
// the board: whether the id is already taken, whether a dependency names a
// task that exists, whether an edge closes a cycle. Board.Validate asks those,
// against the board the events would be written to.
func ValidateDef(d Def) error {
	if err := ValidID(d.ID); err != nil {
		return err
	}
	if err := validateTags(d.Tags); err != nil {
		return fmt.Errorf("%s: %w", d.ID, err)
	}
	if err := validateDependencies(d.ID, d.Dependencies); err != nil {
		return err
	}
	return validateCriteria(d.ID, d.Criteria)
}

// validateTags checks a whole set of tags.
func validateTags(tags map[string]string) error {
	for _, key := range slices.Sorted(maps.Keys(tags)) {
		if err := ValidTag(key, tags[key]); err != nil {
			return err
		}
	}
	return nil
}

// validateDependencies checks a list of dependencies as a list: every id
// readable, none naming the task itself, and none named twice.
//
// A self-dependency is refused here rather than reported as a cycle. It is a
// cycle of one, and a message naming the task twice says less than one saying
// a task cannot wait for itself.
func validateDependencies(id string, deps []string) error {
	seen := make(map[string]struct{}, len(deps))
	for _, on := range deps {
		if err := ValidID(on); err != nil {
			return fmt.Errorf("%s declares a dependency that is not a task id: %w", id, err)
		}
		if SameID(on, id) {
			return fmt.Errorf("%s declares a dependency on itself, and a task cannot wait for itself", id)
		}
		key := NormalizeID(on)
		if _, dup := seen[key]; dup {
			return fmt.Errorf("%s declares a dependency on %s twice, and a dependency is one edge", id, on)
		}
		seen[key] = struct{}{}
	}
	return nil
}

// validateCriteria checks a whole criteria list: every criterion named, every
// name usable in a refusal, every name once, and every criterion saying
// something.
//
// Names are compared exactly, as Def.Criterion compares them. Two criteria
// called `Scripts` and `scripts` are two obligations, and a result naming one
// answers one; folding their case together here would refuse a list nothing
// downstream is confused by.
func validateCriteria(id string, criteria []Criterion) error {
	seen := make(map[string]struct{}, len(criteria))
	for i, c := range criteria {
		if c.Name == "" {
			return fmt.Errorf("criterion %d of %s has no name, and a result answers a criterion by name", i+1, id)
		}
		if err := ValidCriterionName(c.Name); err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
		if strings.TrimSpace(c.Text) == "" {
			return fmt.Errorf("the criterion %q of %s has no text, so nothing says what it asks for", c.Name, id)
		}
		if _, dup := seen[c.Name]; dup {
			return fmt.Errorf("%s declares two criteria called %q, and a result names one of them", id, c.Name)
		}
		seen[c.Name] = struct{}{}
	}
	return nil
}

// ValidCriterionName refuses a name nothing downstream could handle: a name is
// what a result quotes, what a refusal carries -- `uncovered:scripts` -- and
// what an override records.
func ValidCriterionName(name string) error {
	switch {
	case name == "":
		return errors.New("a criterion is named, and this name is empty")
	case strings.TrimSpace(name) != name:
		return fmt.Errorf("the criterion name %q is padded with whitespace, and a name is compared as written", name)
	case strings.Contains(name, refusalSep):
		return fmt.Errorf("the criterion name %q holds %q, which separates the parts of a refusal's name, so an override quoting one could not be read back",
			name, refusalSep)
	}
	for _, r := range name {
		if unicode.IsSpace(r) {
			return fmt.Errorf("the criterion name %q holds %q, which a shell splits rather than passing as one argument", name, r)
		}
	}
	return printable("criterion name", name)
}

// The lengths an object id is written in: sha-1's twenty bytes, and sha-256's
// thirty-two, so that a repository on either hash is readable.
const (
	sha1Hex   = 40
	sha256Hex = 64
)

// ValidTree refuses a tree a result could not be checked against.
//
// A tree is an object id IN FULL, and an abbreviation is refused even though
// git would resolve one today. An abbreviation that is unambiguous now becomes
// ambiguous as the repository grows, so a referent recorded today stops
// resolving later with the object still sitting there -- and the whole of what
// a tree is for is that "the tests passed" has a referent somebody can check
// out and re-run years afterwards. A log on a branch is permanent; a
// seven-character prefix is not.
//
// It is also what makes asking git the question safe. A tree goes into a
// revision argument, so a value beginning with a dash would be read as an
// option by the plumbing that resolves it, and a value hex by construction
// cannot be: that is a guarantee rather than an assumption a call site makes
// (log.go, holdsTree).
func ValidTree(tree string) error {
	switch len(tree) {
	case sha1Hex, sha256Hex:
	case 0:
		return errors.New("a tree is an object id, and this one is empty")
	default:
		return fmt.Errorf("the tree %s is %d characters, and a tree is an object id in full:"+
			" %d hex digits, or %d in a repository on sha-256",
			Shown(tree), len(tree), sha1Hex, sha256Hex)
	}
	for _, r := range tree {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return fmt.Errorf("the tree %s holds %q, and an object id is hex digits", Shown(tree), r)
		}
	}
	return nil
}

// ValidateResults refuses evidence a task's criteria cannot take.
//
// Four rules, and the design states all four. A result names a criterion the
// task declares, because evidence filed against an obligation that does not
// exist is evidence nothing reads. It says something: `data` is required and
// non-empty, since a result that said nothing would record that somebody
// answered a criterion and nothing whatever about how. A tree it names is
// written as an object id in full, which is half of "verified to resolve": the
// other half needs a repository and is asked where a result is written
// (gate.go, resolving). And one act answers a criterion once -- two results
// for one criterion inside one event leave nothing to say which of them
// answered it, while the same criterion answered again in a LATER event is
// ordinary and expected: the later answer is the one the gate reads and the
// earlier one stays in the log.
//
// What it does not do is judge an answer. `exit: 0` and `exit: 1` are both
// acceptable, and the gate is bookkeeping (design, "It does not verify a
// result").
func ValidateResults(d Def, results []Result) error {
	seen := make(map[string]struct{}, len(results))
	for i, r := range results {
		switch {
		case r.Criterion == "":
			return fmt.Errorf("result %d names no criterion, and a result answers one of %s's criteria by name", i+1, d.ID)
		case len(r.Data) == 0:
			return fmt.Errorf("the result for %q of %s carries no data: a result may say anything, and it may not say nothing",
				r.Criterion, d.ID)
		}
		if r.Tree != "" {
			if err := ValidTree(r.Tree); err != nil {
				return fmt.Errorf("the result for %q of %s: %w", r.Criterion, d.ID, err)
			}
		}
		if _, declared := d.Criterion(r.Criterion); !declared {
			return fmt.Errorf("the result for %q of %s names a criterion the task does not declare; it declares %s",
				r.Criterion, d.ID, criteriaNames(d.Criteria))
		}
		if _, dup := seen[r.Criterion]; dup {
			return fmt.Errorf("two results in one act answer %q of %s, and nothing would say which of them answered it",
				r.Criterion, d.ID)
		}
		seen[r.Criterion] = struct{}{}
		if _, err := json.Marshal(r.Data); err != nil {
			return fmt.Errorf("the data of the result for %q of %s does not encode: %w", r.Criterion, d.ID, err)
		}
	}
	return nil
}

// criteriaNames lists a task's criteria for a message that says what a
// mistyped name could have meant.
func criteriaNames(criteria []Criterion) string {
	if len(criteria) == 0 {
		return "none at all"
	}
	names := make([]string, 0, len(criteria))
	for _, c := range criteria {
		names = append(names, strconv.Quote(c.Name))
	}
	return strings.Join(names, ", ")
}

// criteriaDomain separates this hash from the event id's: see Event.ID.
const criteriaDomain = "pitmaster.criteria"

// CriteriaPin pins the obligations a judgment was made against: a task's id and
// its acceptance criteria, and nothing else.
//
// It is not a hash of the whole definition. A judgment pinned to that one is
// unpinned by a rewritten dependency or a new tag, neither of which says
// anything about what the task had to satisfy, and comparing two judgments
// through it would report a difference on every edit. The id is in so that two
// tasks with identical criteria cannot share a pin and let a mix-up between
// them pass unseen.
//
// Whitespace inside a criterion's text is normalized away, because reflowing a
// line is not a change to the obligation; a name and a command are pinned
// exactly, a name being what a result quotes and a command being what somebody
// would run.
//
// The schema version is deliberately not hashed, for Event.ID's reason: a pin
// is quoted by events already written, and a version in the rendering would
// re-spell every one of them the first time the encoding changed.
func CriteriaPin(id string, criteria []Criterion) string {
	buf := make([]byte, 0, 256)
	buf = appendFramed(buf, criteriaDomain)
	buf = appendFramed(buf, id)
	buf = appendFramed(buf, strconv.Itoa(len(criteria)))
	for _, c := range criteria {
		buf = appendFramed(buf, c.Name)
		buf = appendFramed(buf, normalized(c.Text))
		buf = appendFramed(buf, c.Command)
	}
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:])
}

// normalized collapses the whitespace inside a criterion's text, so that
// reflowing a line is not a change to the obligation it states.
func normalized(text string) string { return strings.Join(strings.Fields(text), " ") }

// TagsOf renders a tag map as the sorted list an event carries, so that one
// set of tags has one rendering whatever order a caller built the map in.
func TagsOf(tags map[string]string) []Tag {
	out := make([]Tag, 0, len(tags))
	for _, key := range slices.Sorted(maps.Keys(tags)) {
		out = append(out, Tag{Key: key, Value: tags[key]})
	}
	return out
}
