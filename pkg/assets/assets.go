package assets

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/caarlos0/log"
	"github.com/cheggaaa/pb"
	"github.com/h2non/filetype"
	"github.com/h2non/filetype/matchers"
	"github.com/h2non/filetype/types"
	"github.com/krolaw/zipstream"
	"github.com/marcosnils/bin/pkg/config"
	"github.com/marcosnils/bin/pkg/httpclient"
	"github.com/marcosnils/bin/pkg/options"
	bstrings "github.com/marcosnils/bin/pkg/strings"
	"github.com/xi2/xz"
)

var (
	msiType = filetype.AddType("msi", "application/octet-stream")
	ascType = filetype.AddType("asc", "text/plain")
)

type Asset struct {
	Name string
	// Some providers (like gitlab) have non-descriptive names for files,
	// so we're using this DisplayName as a helper to produce prettier
	// outputs for bin
	DisplayName string
	URL         string
}

func (g Asset) String() string {
	if g.DisplayName != "" {
		return g.DisplayName
	}
	return g.Name
}

type FilteredAsset struct {
	RepoName     string
	Name         string
	DisplayName  string
	URL          string
	score        int
	ExtraHeaders map[string]string
}

type finalFile struct {
	Source      io.Reader
	Name        string
	PackagePath string
}

type platformResolver interface {
	GetOS() []string
	GetArch() []string
	GetOSSpecificExtensions() []string
}

type Filter struct {
	opts            *FilterOpts
	repoName        string
	name            string
	packagePath     string
	namePatternUsed bool
	preferredUsed   bool
}

type FilterOpts struct {
	SkipScoring   bool
	SkipPathCheck bool

	// In case of updates, we're sending the previous version package path
	// so in case it's the same one, we can re-use it.
	PackageName string

	// If target file is in a package format (tar, zip,etc) use this
	// variable to filter the resulting outputs. This is very useful
	// so we don't prompt the user to pick the file again on updates
	PackagePath string

	// NamePattern is a glob pattern for selecting assets. If it contains a
	// slash, the part before the slash matches top-level release asset names
	// and the part after matches files inside archives. Without a slash the
	// whole pattern matches top-level asset names only.
	NamePattern string

	// PreferredAsset is the top-level asset name chosen on a previous
	// install/upgrade and PreferredVersion is the version it was chosen at.
	// On upgrades, FilterAssets compares the version-stripped form of this
	// name against the version-stripped current candidates so the same
	// artefact can be re-selected even though release names embed the version.
	// CurrentVersion is the version of the release being fetched, used to
	// strip the version from candidate names.
	PreferredAsset   string
	PreferredVersion string
	CurrentVersion   string

	// AutoSelectPreferred selects the asset matching PreferredAsset without
	// prompting when exactly one candidate matches. Used by `ensure`, which
	// re-installs an already-chosen artefact at a known version.
	AutoSelectPreferred bool
}

type runtimeResolver struct{}

func (runtimeResolver) GetOS() []string {
	return config.GetOS()
}

func (runtimeResolver) GetArch() []string {
	return config.GetArch()
}

func (runtimeResolver) GetOSSpecificExtensions() []string {
	return config.GetOSSpecificExtensions()
}

var resolver platformResolver = runtimeResolver{}

func (g FilteredAsset) String() string {
	if g.DisplayName != "" {
		return g.DisplayName
	}
	return g.Name
}

func NewFilter(opts *FilterOpts) *Filter {
	return &Filter{opts: opts}
}

// FilterAssets receives a slice of assets and tries to select the proper one,
// prompting the user to choose manually when it can't determine a single match.
func (f *Filter) FilterAssets(repoName string, as []*Asset) (*FilteredAsset, error) {
	if f.opts.NamePattern != "" && !f.namePatternUsed {
		var err error
		as, err = f.applyNamePattern(as)
		if err != nil {
			return nil, err
		}
	}

	if f.opts.PackageName != "" {
		for _, a := range as {
			if a.Name == f.opts.PackageName {
				log.Debugf("Asset %q matches PackageName exactly, selecting automatically", a.Name)
				return &FilteredAsset{RepoName: repoName, Name: a.Name, DisplayName: a.DisplayName, URL: a.URL}, nil
			}
		}
	}

	// On upgrades, identify the artefact chosen previously so it can be
	// offered as the default in the prompt. Asset names embed the version, so
	// compare the version-stripped forms. The preference only applies to the
	// top-level asset list (preferredUsed guards against the recursive call for
	// files inside an archive, which is already handled by PackagePath).
	var preferred string
	var preferredAsset *Asset
	if f.opts.PreferredAsset != "" && !f.preferredUsed {
		f.preferredUsed = true
		preferred = SanitizeName(f.opts.PreferredAsset, f.opts.PreferredVersion)
		var prefMatches []*Asset
		for _, a := range as {
			if SanitizeName(a.Name, f.opts.CurrentVersion) == preferred {
				prefMatches = append(prefMatches, a)
			}
		}
		if len(prefMatches) == 1 {
			preferredAsset = prefMatches[0]
			if f.opts.AutoSelectPreferred {
				log.Debugf("Asset %q matches previously selected artefact, selecting automatically", preferredAsset.Name)
				return &FilteredAsset{RepoName: repoName, Name: preferredAsset.Name, DisplayName: preferredAsset.DisplayName, URL: preferredAsset.URL}, nil
			}
			log.Debugf("Asset %q matches previously selected artefact, offering it as the default", preferredAsset.Name)
		}
	}

	var matches []*FilteredAsset
	switch {
	case len(as) == 1:
		a := as[0]
		matches = []*FilteredAsset{{RepoName: repoName, Name: a.Name, URL: a.URL}}
	case f.opts.SkipScoring:
		log.Debugf("--all flag was supplied, skipping scoring")
		matches = toFilteredAssets(repoName, as)
	default:
		matches = f.scoreAssets(repoName, as)
	}

	// Make sure the previously selected artefact is always among the prompted
	// options (scoring may otherwise drop it) so it can be shown as the default.
	if preferredAsset != nil {
		found := false
		for _, m := range matches {
			if m.Name == preferredAsset.Name {
				found = true
				break
			}
		}
		if !found {
			matches = append(matches, &FilteredAsset{RepoName: repoName, Name: preferredAsset.Name, DisplayName: preferredAsset.DisplayName, URL: preferredAsset.URL})
		}
	}

	return selectCandidate(matches, toFilteredAssets(repoName, as), preferred, f.opts.CurrentVersion)
}

// applyNamePattern filters assets to those matching the asset portion of
// NamePattern (the part before the first slash, if any).
func (f *Filter) applyNamePattern(as []*Asset) ([]*Asset, error) {
	f.namePatternUsed = true
	pattern := f.opts.NamePattern
	if idx := strings.Index(pattern, "/"); idx >= 0 {
		pattern = pattern[:idx]
	}
	var matches []*Asset
	for _, a := range as {
		matched, err := filepath.Match(pattern, a.Name)
		if err != nil {
			return nil, fmt.Errorf("invalid name pattern %q: %w", pattern, err)
		}
		if matched {
			matches = append(matches, a)
		}
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("no assets matching pattern %q", pattern)
	}
	return matches, nil
}

// toFilteredAssets converts a raw asset slice to FilteredAssets with no scoring.
func toFilteredAssets(repoName string, as []*Asset) []*FilteredAsset {
	out := make([]*FilteredAsset, len(as))
	for i, a := range as {
		out[i] = &FilteredAsset{RepoName: repoName, Name: a.Name, DisplayName: a.DisplayName, URL: a.URL}
	}
	return out
}

// scoreAssets scores each asset by OS/arch/extension relevance and returns
// only those tied for the highest score.
func (f *Filter) scoreAssets(repoName string, as []*Asset) []*FilteredAsset {
	scores := map[string]int{repoName: 1}
	for _, os := range resolver.GetOS() {
		scores[os] = 10
	}
	for _, arch := range resolver.GetArch() {
		scores[arch] = 5
	}
	for _, ext := range resolver.GetOSSpecificExtensions() {
		scores[ext] = 15
	}

	scoreKeys := make([]string, 0, len(scores))
	for key := range scores {
		scoreKeys = append(scoreKeys, strings.ToLower(key))
	}

	var matches []*FilteredAsset
	for _, a := range as {
		if s := scoreAsset(a.Name, scores, scoreKeys); s > 0 {
			matches = append(matches, &FilteredAsset{RepoName: repoName, Name: a.Name, DisplayName: a.DisplayName, URL: a.URL, score: s})
		}
	}
	return keepHighestScored(matches)
}

// scoreAsset returns the total score for a single asset name, or 0 if it
// doesn't qualify (unsupported extension or no keyword matches).
func scoreAsset(name string, scores map[string]int, scoreKeys []string) int {
	if !bstrings.ContainsAny(strings.ToLower(name), scoreKeys) || !isSupportedExt(name) {
		return 0
	}
	total := 0
	for toMatch, score := range scores {
		if strings.Contains(strings.ToLower(name), strings.ToLower(toMatch)) {
			log.Debugf("Candidate %s contains %s. Adding score %d", name, toMatch, score)
			total += score
		}
	}
	return total
}

// keepHighestScored filters matches down to those tied for the top score.
func keepHighestScored(matches []*FilteredAsset) []*FilteredAsset {
	highest := 0
	for _, m := range matches {
		if m.score > highest {
			highest = m.score
		}
	}
	var out []*FilteredAsset
	for _, m := range matches {
		if m.score >= highest {
			log.Debugf("Keeping %v (URL %v) with highest score %v", m.Name, m.URL, m.score)
			out = append(out, m)
		} else {
			log.Debugf("Removing %v (URL %v) with score %v lower than %v", m.Name, m.URL, m.score, highest)
		}
	}
	return out
}

// selectCandidate returns the single best match, or prompts the user when
// multiple candidates remain. Returns an error if there are no candidates.
// allAssets is the full unfiltered list offered as a fallback "List all" option.
// preferred is the version-stripped name of the previously selected artefact
// (empty when there is none); when prompting, the candidate matching it is
// offered as the default so pressing Enter keeps the same artefact. version is
// the current release version, used to strip the version from candidate names.
func selectCandidate(matches []*FilteredAsset, allAssets []*FilteredAsset, preferred, version string) (*FilteredAsset, error) {
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("Could not find any compatible files")
	case 1:
		return matches[0], nil
	}

	generic := make([]fmt.Stringer, len(matches))
	for i, m := range matches {
		generic[i] = m
	}
	sort.SliceStable(generic, func(i, j int) bool {
		return generic[i].String() < generic[j].String()
	})
	if len(allAssets) > len(matches) {
		generic = append(generic, options.LiteralStringer("Show all"))
	}
	choice, err := options.SelectWithDefault("Showing "+strconv.Itoa(len(matches))+" assets out of "+strconv.Itoa(len(allAssets))+". Select an option ", generic, defaultIndex(generic, preferred, version))
	if err != nil {
		return nil, err
	}
	if _, ok := choice.(options.LiteralStringer); ok {
		all := make([]fmt.Stringer, len(allAssets))
		for i, a := range allAssets {
			all[i] = a
		}
		sort.SliceStable(all, func(i, j int) bool {
			return all[i].String() < all[j].String()
		})
		choice, err = options.SelectWithDefault("Select from all available assets:", all, defaultIndex(all, preferred, version))
		if err != nil {
			return nil, err
		}
	}
	return choice.(*FilteredAsset), nil
}

// defaultIndex returns the index of the option whose version-stripped name
// matches preferred, or -1 when there is no preference or no match.
func defaultIndex(opts []fmt.Stringer, preferred, version string) int {
	if preferred == "" {
		return -1
	}
	for i, o := range opts {
		if fa, ok := o.(*FilteredAsset); ok && SanitizeName(fa.Name, version) == preferred {
			return i
		}
	}
	return -1
}

// SanitizeName removes irrelevant information from the
// file name in case it exists
func SanitizeName(name, version string) string {
	name = strings.ToLower(name)
	replacements := []string{}

	// TODO maybe instead of doing this put everything in a map (set) and then
	// generate the replacements? IDK.
	firstPass := true
	for _, osName := range resolver.GetOS() {
		for _, archName := range resolver.GetArch() {
			replacements = append(replacements, "_"+osName+archName, "")
			replacements = append(replacements, "-"+osName+archName, "")
			replacements = append(replacements, "."+osName+archName, "")

			if firstPass {
				replacements = append(replacements, "_"+archName, "")
				replacements = append(replacements, "-"+archName, "")
				replacements = append(replacements, "."+archName, "")
			}
		}

		replacements = append(replacements, "_"+osName, "")
		replacements = append(replacements, "-"+osName, "")
		replacements = append(replacements, "."+osName, "")

		firstPass = false

	}

	replacements = append(replacements, "_"+version, "")
	replacements = append(replacements, "_"+strings.TrimPrefix(version, "v"), "")
	replacements = append(replacements, "-"+version, "")
	replacements = append(replacements, "-"+strings.TrimPrefix(version, "v"), "")
	r := strings.NewReplacer(replacements...)
	return r.Replace(name)
}

// ProcessURL processes a FilteredAsset by uncompressing/unarchiving the URL of the asset.
func (f *Filter) ProcessURL(gf *FilteredAsset) (*finalFile, error) {
	f.name = gf.Name
	// We're not closing the body here since the caller is in charge of that
	req, err := http.NewRequest(http.MethodGet, gf.URL, nil)
	if err != nil {
		return nil, err
	}
	for name, value := range gf.ExtraHeaders {
		req.Header.Add(name, value)
	}
	log.Debugf("Checking binary from %s", gf.URL)
	client := *httpclient.Client
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		// net/http drops Authorization when a redirect leaves the host, but
		// it doesn't know about GitLab's header
		if !httpclient.SameOrigin(r.URL, req.URL) {
			r.Header.Del("PRIVATE-TOKEN")
		}
		return nil
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}

	if res.StatusCode > 299 || res.StatusCode < 200 {
		return nil, fmt.Errorf("%d response when checking binary from %s", res.StatusCode, gf.URL)
	}

	// We're caching the whole file into memory so we can prompt
	// the user which file they want to download

	log.Infof("Starting download of %s", gf.URL)
	bar := pb.Full.Start64(res.ContentLength)
	barReader := bar.NewProxyReader(res.Body)
	defer bar.Finish()
	buf := new(bytes.Buffer)
	_, err = io.Copy(buf, barReader)
	if err != nil {
		return nil, err
	}
	bar.Finish()
	return f.processReader(buf)
}

func (f *Filter) processReader(r io.Reader) (*finalFile, error) {
	var buf bytes.Buffer
	tee := io.TeeReader(r, &buf)

	t, err := filetype.MatchReader(tee)
	if err != nil {
		return nil, err
	}

	outputFile := io.MultiReader(&buf, r)

	// A .jar is a zip archive by magic, but it's an executable unit on its own
	// (java -jar) so it must be kept intact rather than unpacked.
	if t == matchers.TypeZip && isJar(f.name) {
		log.Debugf("Treating %s as a jar file, skipping extraction", f.name)
		return &finalFile{Source: outputFile, Name: f.name, PackagePath: f.packagePath}, nil
	}

	type processorFunc func(repoName string, r io.Reader) (*finalFile, error)
	var processor processorFunc
	switch t {
	case matchers.TypeGz:
		processor = f.processGz
	case matchers.TypeTar:
		processor = f.processTar
	case matchers.TypeXz:
		processor = f.processXz
	case matchers.TypeBz2:
		processor = f.processBz2
	case matchers.TypeZip:
		processor = f.processZip
	}

	if processor != nil {
		// log.Debugf("Processing %s file %s with %s", repoName, name, runtime.FuncForPC(reflect.ValueOf(processor).Pointer()).Name())
		outFile, err := processor(f.repoName, outputFile)
		if err != nil {
			return nil, err
		}

		outputFile = outFile.Source

		f.name = outFile.Name
		f.packagePath = outFile.PackagePath

		// In case of e.g. a .tar.gz, process the uncompressed archive by calling recursively
		return f.processReader(outputFile)
	}

	return &finalFile{Source: outputFile, Name: f.name, PackagePath: f.packagePath}, err
}

// packagePathMatches reports whether an archive entry matches the package
// path stored on a previous install. Paths often embed the release version
// (e.g. tool-v1.0.0-linux-amd64/tool), so when the exact comparison fails the
// version-stripped forms are compared: the stored path is stripped of the
// version it was recorded at (PreferredVersion) and the entry of the version
// being fetched (CurrentVersion).
func (f *Filter) packagePathMatches(entryName string) bool {
	if entryName == f.opts.PackagePath {
		return true
	}
	return SanitizeName(entryName, f.opts.CurrentVersion) == SanitizeName(f.opts.PackagePath, f.opts.PreferredVersion)
}

// processGz receives a tar.gz file and returns the
// correct file for bin to download
func (f *Filter) processGz(_ string, r io.Reader) (*finalFile, error) {
	gr, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}

	n := f.decompressedName()
	if gr.Name != "" {
		n = filepath.Base(gr.Name)
	}

	return &finalFile{Source: gr, Name: n}, nil
}

// decompressedName derives the name of a bare compressed binary from the
// asset name by dropping the compression extension, as bzip2 and xz streams
// (and gzip streams written without a header name) carry no file name.
func (f *Filter) decompressedName() string {
	return strings.TrimSuffix(f.name, filepath.Ext(f.name))
}

func (f *Filter) processTar(name string, r io.Reader) (*finalFile, error) {
	tr := tar.NewReader(r)
	files := map[string]archiveFile{}
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		} else if header.FileInfo().IsDir() {
			continue
		}

		if header.Typeflag == tar.TypeReg {
			// TODO we're basically reading all the files
			// isn't there a way just to store the reference
			// where this data is so we don't have to do this or
			// re-scan the archive twice afterwards?
			bs, err := io.ReadAll(tr)
			if err != nil {
				return nil, err
			}
			files[header.Name] = archiveFile{data: bs, executable: header.FileInfo().Mode()&0o111 != 0}
		}
	}
	return f.selectArchiveFile("tar", name, files)
}

func (f *Filter) processBz2(name string, r io.Reader) (*finalFile, error) {
	br := bzip2.NewReader(r)

	return &finalFile{Source: br, Name: f.decompressedName()}, nil
}

func (f *Filter) processXz(name string, r io.Reader) (*finalFile, error) {
	xr, err := xz.NewReader(r, 0)
	if err != nil {
		return nil, err
	}

	return &finalFile{Source: xr, Name: f.decompressedName()}, nil
}

func (f *Filter) processZip(name string, r io.Reader) (*finalFile, error) {
	zr := zipstream.NewReader(r)
	files := map[string]archiveFile{}
	for {
		header, err := zr.Next()
		if err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		} else if header.Mode().IsDir() {
			continue
		}

		// TODO we're basically reading all the files
		// isn't there a way just to store the reference
		// where this data is so we don't have to do this or
		// re-scan the archive twice afterwards?
		bs, err := io.ReadAll(zr)
		if err != nil {
			return nil, err
		}
		files[header.Name] = archiveFile{data: bs, executable: header.Mode()&0o111 != 0}
	}
	return f.selectArchiveFile("zip", name, files)
}

type archiveFile struct {
	data       []byte
	executable bool
}

// selectArchiveFile picks the file to install from an archive: the one at the
// stored package path or, without one, the best match for name.
func (f *Filter) selectArchiveFile(kind, name string, files map[string]archiveFile) (*finalFile, error) {
	if len(files) == 0 {
		return nil, fmt.Errorf("no files found in %s archive", kind)
	}

	moved := false
	if f.opts.PackagePath != "" && !f.opts.SkipPathCheck {
		log.Debugf("Processing %s with PackagePath %s", kind, f.opts.PackagePath)
		matching := map[string]archiveFile{}
		for n, file := range files {
			if f.packagePathMatches(n) {
				matching[n] = file
			}
		}
		if len(matching) > 0 {
			files = matching
		} else {
			moved = true
		}
	}

	candidates := map[string][]byte{}
	for n, file := range files {
		if file.executable {
			candidates[n] = file.data
		}
	}
	if len(candidates) > 0 {
		log.Debugf("Filtering %s candidates to %d executable file(s)", kind, len(candidates))
	} else {
		log.Debugf("No executable files found in %s archive, considering all files", kind)
		for n, file := range files {
			candidates[n] = file.data
		}
	}

	candidates, err := f.applyFilePattern(candidates)
	if err != nil {
		return nil, err
	}

	var selected string
	if moved {
		selected, err = f.selectMovedFile(slices.Sorted(maps.Keys(candidates)))
		if err != nil {
			return nil, err
		}
	} else {
		as := make([]*Asset, 0, len(candidates))
		for n := range candidates {
			as = append(as, &Asset{Name: n})
		}
		choice, err := f.FilterAssets(name, as)
		if err != nil {
			return nil, err
		}
		selected = choice.String()
	}

	// return base of selected file since archives usually have folders inside
	return &finalFile{Source: bytes.NewReader(candidates[selected]), Name: filepath.Base(selected), PackagePath: selected}, nil
}

// selectMovedFile picks the replacement for a stored package path that is no
// longer in the archive. Candidates aren't scored: that could silently replace
// the installed binary with another one that matches the repo name better.
func (f *Filter) selectMovedFile(names []string) (string, error) {
	log.Warnf("%s is no longer in the archive", f.opts.PackagePath)
	if len(names) == 1 {
		log.Infof("Using %s, the only candidate", names[0])
		return names[0], nil
	}

	// offer the file with the same name as the default, unless it's ambiguous
	base := SanitizeName(filepath.Base(f.opts.PackagePath), f.opts.PreferredVersion)
	sameName, defaultIdx := 0, -1
	opts := make([]fmt.Stringer, len(names))
	for i, n := range names {
		opts[i] = options.LiteralStringer(n)
		if SanitizeName(filepath.Base(n), f.opts.CurrentVersion) == base {
			sameName++
			defaultIdx = i
		}
	}
	if sameName != 1 {
		defaultIdx = -1
	}

	choice, err := options.SelectWithDefault("Select the file to use from now on:", opts, defaultIdx)
	if err != nil {
		return "", fmt.Errorf("%s is no longer in the archive and no other file was selected from [%s]: %w", f.opts.PackagePath, strings.Join(names, ", "), err)
	}
	return choice.(options.LiteralStringer).String(), nil
}

// applyFilePattern filters files by the path portion of NamePattern (the part
// after the first slash). Each entry is matched against both its full path and
// its base name, so "mytool" matches "dir/mytool". If NamePattern has no slash
// the map is returned unchanged.
func (f *Filter) applyFilePattern(files map[string][]byte) (map[string][]byte, error) {
	idx := strings.Index(f.opts.NamePattern, "/")
	if idx < 0 {
		return files, nil
	}
	filePattern := f.opts.NamePattern[idx+1:]
	filtered := make(map[string][]byte)
	for n, data := range files {
		matched, err := filepath.Match(filePattern, n)
		if err != nil {
			return nil, fmt.Errorf("invalid path pattern %q: %w", filePattern, err)
		}
		if !matched {
			if matched, err = filepath.Match(filePattern, filepath.Base(n)); err != nil {
				return nil, fmt.Errorf("invalid path pattern %q: %w", filePattern, err)
			}
		}
		if matched {
			filtered[n] = data
		}
	}
	if len(filtered) == 0 {
		return nil, fmt.Errorf("no files in archive matching pattern %q", filePattern)
	}
	return filtered, nil
}

// isSupportedExt checks if this provider supports
// dealing with this specific file extension
// nonBinaryExts lists extensions that are never installable binaries or archives.
// These are excluded from scoring so they don't compete with real assets.
var nonBinaryExts = map[string]bool{
	"txt":    true,
	"sha256": true,
	"sha512": true,
	"sha1":   true,
	"md5":    true,
	"b3":     true,
	"sum":    true,
	"sig":    true,
	"pem":    true,
	"json":   true,
	"yaml":   true,
	"yml":    true,
	"sbom":   true,
}

// isJar reports whether the file name denotes a Java archive.
func isJar(filename string) bool {
	return strings.EqualFold(filepath.Ext(filename), ".jar")
}

func isSupportedExt(filename string) bool {
	if ext := strings.TrimPrefix(filepath.Ext(filename), "."); len(ext) > 0 {
		if nonBinaryExts[strings.ToLower(ext)] {
			log.Debugf("Filename %s doesn't have a supported extension", filename)
			return false
		}
		switch filetype.GetType(ext) {
		case msiType, matchers.TypeDeb, matchers.TypeRpm, ascType:
			log.Debugf("Filename %s doesn't have a supported extension", filename)
			return false
		case matchers.TypeGz, types.Unknown, matchers.TypeZip, matchers.TypeXz, matchers.TypeTar, matchers.TypeBz2, matchers.TypeExe:
			break
		default:
			log.Debugf("Filename %s doesn't have a supported extension", filename)
			return false
		}
	}

	return true
}

// windowsScriptExts lists script extensions Windows runs directly, such as
// the .cmd wrapper written by the docker provider.
var windowsScriptExts = map[string]bool{
	".cmd": true,
	".bat": true,
	".ps1": true,
}

// CheckExecutable reports an error when the content of r is not something
// that can be run: an ELF, PE or Mach-O binary, a script with a shebang, a
// .jar or a Windows script. It returns a reader that yields the full content
// of r, including the bytes read for the check.
func CheckExecutable(name string, r io.Reader) (io.Reader, error) {
	br := bufio.NewReader(r)
	head, err := br.Peek(262)
	if err != nil && err != io.EOF && err != bufio.ErrBufferFull {
		return nil, err
	}

	if bytes.HasPrefix(head, []byte("#!")) {
		return br, nil
	}

	ext := strings.ToLower(filepath.Ext(name))
	if windowsScriptExts[ext] {
		return br, nil
	}

	t, err := filetype.Match(head)
	if err != nil {
		return nil, err
	}
	switch {
	case t == matchers.TypeElf, t == matchers.TypeExe, t == matchers.TypeMachO:
		return br, nil
	case t == matchers.TypeZip && isJar(name):
		return br, nil
	}

	kind := t.MIME.Value
	if t == types.Unknown {
		kind = "unknown content"
	}
	return nil, fmt.Errorf("%s is not an executable file (detected %s)", name, kind)
}
