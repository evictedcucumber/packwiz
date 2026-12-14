package modrinth

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/evictedcucumber/packwiz/cmd"
	"github.com/evictedcucumber/packwiz/core"
	"github.com/evictedcucumber/packwiz/internal/notice"
	"github.com/evictedcucumber/packwiz/internal/ui"
	modrinthApi "github.com/evictedcucumber/packwiz/modrinth/api"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/unascribed/FlexVer/go/flexver"
)

var modrinthCmd = &cobra.Command{
	Use:     "modrinth",
	Aliases: []string{"mr"},
	Short:   "Manage modrinth-based mods",
}

var mrDefaultClient = modrinthApi.NewClient(core.HTTPClient)

func init() {
	cmd.Add(modrinthCmd)
	modrinthCmd.AddCommand(cmd.UpdateCmd, cmd.PinCmd, cmd.UnpinCmd, cmd.MarkDependencyCmd, cmd.UnmarkDependencyCmd)
	core.Updaters["modrinth"] = mrUpdater{}

	mrDefaultClient.UserAgent = userAgent()
}

// userAgent names the project and its version, with no way to contact a person.
func userAgent() string {
	version := "dev"
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		version = info.Main.Version
	}
	return "evictedcucumber/packwiz/" + version
}

// "Loaders" that are supported regardless of the configured mod loaders
var defaultMRLoaders = []string{
	// TODO: check if Canvas/Iris/Optifine are installed? suggest installing them?
	"canvas",
	"iris",
	"optifine",
	"vanilla",   // Core shaders
	"minecraft", // Resource packs
}

var withDatapackPathMRLoaders = []string{
	"canvas",
	"iris",
	"optifine",
	"vanilla",   // Core shaders
	"minecraft", // Resource packs
	// TODO: check if a datapack loader is installed; suggest installing one?
	"datapack", // Datapacks (requires a datapack loader)
}

var loaderFolders = map[string]string{
	"neoforge":   "mods",
	"modloader":  "mods",
	"rift":       "mods",
	"bukkit":     "plugins",
	"spigot":     "plugins",
	"paper":      "plugins",
	"purpur":     "plugins",
	"sponge":     "plugins",
	"bungeecord": "plugins",
	"waterfall":  "plugins",
	"velocity":   "plugins",
	"canvas":     "resourcepacks",
	"iris":       "shaderpacks",
	"optifine":   "shaderpacks",
	"vanilla":    "resourcepacks",
}

// Preference list for loader types, for comparing files where the version is the same - more preferred is lower
var loaderPreferenceList = []string{
	"neoforge",
	"modloader",
	"rift",
	// Prefer mods to plugins
	"sponge",
	// Prefer newer Bukkit forks
	"purpur",
	"paper",
	"spigot",
	"bukkit",
	"velocity",
	// Prefer newer BungeeCord forks
	"waterfall",
	"bungeecord",
	// Prefer Canvas shaders to Iris shaders to Optifine shaders to core shaders
	"canvas",
	"iris",
	"optifine",
	"vanilla",
	// Prefer mods to datapacks
	"datapack",
	// Prefer mods to resource packs?! Idk this is just here for completeness
	"minecraft",
}

// Groups of loaders that should be treated the same as the key, if both versions support the key
// i.e. the key is a more "generic" loader; support for it implies support for the whole group
// This is useful when authors forget to add Purpur etc. to all versions
// TODO: make abstracted from source backend
var loaderCompatGroups = map[string][]string{
	"bukkit":     {"purpur", "paper", "spigot"},
	"bungeecord": {"waterfall"},
}

func getProjectTypeFolder(projectType string, fileLoaders []string, packLoaders []string) (string, error) {
	if projectType == "modpack" {
		return "", errors.New("this command should not be used to add Modrinth modpacks, and importing of Modrinth modpacks is not yet supported")
	} else if projectType == "resourcepack" {
		return "resourcepacks", nil
	} else if projectType == "shader" {
		bestLoaderIdx := math.MaxInt
		for _, v := range fileLoaders {
			idx := slices.Index(loaderPreferenceList, v)
			if idx != -1 && idx < bestLoaderIdx {
				bestLoaderIdx = idx
			}
		}
		if bestLoaderIdx < math.MaxInt {
			if folder := loaderFolders[loaderPreferenceList[bestLoaderIdx]]; folder != "" {
				return folder, nil
			}
		}
		return "shaderpacks", nil
	} else if projectType == "mod" {
		// Look up pack loaders in the list of loaders
		bestLoaderIdx := math.MaxInt
		for _, v := range fileLoaders {
			if slices.Contains(packLoaders, v) {
				idx := slices.Index(loaderPreferenceList, v)
				if idx != -1 && idx < bestLoaderIdx {
					bestLoaderIdx = idx
				}
			}
		}
		if bestLoaderIdx < math.MaxInt {
			if folder := loaderFolders[loaderPreferenceList[bestLoaderIdx]]; folder != "" {
				return folder, nil
			}
		}

		// Datapack loader is "datapack"
		if slices.Contains(fileLoaders, "datapack") {
			if viper.GetString("datapack-folder") != "" {
				return viper.GetString("datapack-folder"), nil
			} else {
				return "", errors.New("set the datapack-folder option to use datapacks")
			}
		}
		// Default to "mods" for mod type
		return "mods", nil
	} else {
		return "", fmt.Errorf("unknown project type %s", projectType)
	}
}

var urlRegexes = [...]*regexp.Regexp{
	// Slug/version number regex from https://github.com/modrinth/labrinth/blob/1679a3f844497d756d0cf272c5374a5236eabd42/src/util/validate.rs#L8
	regexp.MustCompile("^https?://(www\\.)?modrinth\\.com/(?P<urlCategory>[^/]+)/(?P<slug>[a-zA-Z0-9!@$()`.+,_\"-]{3,64})(?:/version/(?P<version>[a-zA-Z0-9!@$()`.+,_\"-]{1,32}))?(?:[/?#].*)?$"),
	// Version/project IDs are more restrictive: [a-zA-Z0-9]+ (base62)
	regexp.MustCompile("^https?://cdn\\.modrinth\\.com/data/(?P<slug>[a-zA-Z0-9]+)/versions/(?P<versionID>[a-zA-Z0-9]+)/(?P<filename>[^/]+)$"),
}

var urlCategories = []string{
	"mod", "plugin", "datapack", "shader", "resourcepack", "modpack",
}

func parseUrl(input string, slug *string, version *string, versionID *string, filename *string) (err error) {
	for _, r := range urlRegexes {
		matches := r.FindStringSubmatch(input)
		if matches != nil {
			if i := r.SubexpIndex("urlCategory"); i >= 0 {
				if !slices.Contains(urlCategories, matches[i]) {
					return errors.New("unknown project type: " + matches[i])
				}
			}
			if i := r.SubexpIndex("slug"); i >= 0 {
				*slug = matches[i]
			}
			if i := r.SubexpIndex("version"); i >= 0 {
				*version = matches[i]
			}
			if i := r.SubexpIndex("versionID"); i >= 0 {
				*versionID = matches[i]
			}
			if i := r.SubexpIndex("filename"); i >= 0 {
				parsed, err := url.PathUnescape(matches[i])
				if err != nil {
					return err
				}
				*filename = parsed
			}
			return nil
		}
	}
	return errors.New("not a valid Modrinth URL")
}

func compareLoaderLists(a []string, b []string) int32 {
	var compat []string
	for k, v := range loaderCompatGroups {
		if slices.Contains(a, k) && slices.Contains(b, k) {
			// Prerequisite loader is in both lists; add compat group
			compat = append(compat, v...)
		}
	}
	// Prefer loaders; principally mods over datapacks (Modrinth backend handles filtering)
	minIdxA := math.MaxInt
	for _, v := range a {
		if slices.Contains(compat, v) {
			// Ignore loaders in compat groups for comparison
			continue
		}
		idx := slices.Index(loaderPreferenceList, v)
		if idx != -1 && idx < minIdxA {
			minIdxA = idx
		}
	}
	minIdxB := math.MaxInt
	for _, v := range b {
		if slices.Contains(compat, v) {
			// Ignore loaders in compat groups for comparison
			continue
		}
		idx := slices.Index(loaderPreferenceList, v)
		if idx != -1 && idx < minIdxA {
			return 1 // B has more preferable loaders
		}
		if idx != -1 && idx < minIdxB {
			minIdxB = idx
		}
	}
	if minIdxA < minIdxB {
		return -1 // A has more preferable loaders
	}
	return 0
}

// versionReleaseType treats a version without a type as a release
func versionReleaseType(v *modrinthApi.Version) string {
	if v.VersionType != nil && *v.VersionType != "" {
		return *v.VersionType
	}
	return core.ReleaseTypeRelease
}

func filterVersionsByReleaseType(versions []*modrinthApi.Version, releaseType string) []*modrinthApi.Version {
	var filtered []*modrinthApi.Version
	for _, v := range versions {
		if core.ReleaseTypeAccepts(releaseType, versionReleaseType(v)) {
			filtered = append(filtered, v)
		}
	}
	return filtered
}

const versionNumberSeparators = "-_+ "

var loaderTagRegexps sync.Map // loader alternation -> *regexp.Regexp

func loaderTagRegexp(loaders string) *regexp.Regexp {
	if cached, ok := loaderTagRegexps.Load(loaders); ok {
		return cached.(*regexp.Regexp)
	}
	tag := regexp.MustCompile(`(?i)(^|[` + versionNumberSeparators + `])(?:` + loaders + `)([` + versionNumberSeparators + `]|$)`)
	loaderTagRegexps.Store(loaders, tag)
	return tag
}

// comparableVersionNumber strips the loader tags ("neoforge_1.21-2.0.8") that authors add and change between releases,
// as FlexVer would otherwise order them as text against numbers.
func comparableVersionNumber(v *modrinthApi.Version) string {
	number := versionNumberOf(v)
	var loaders []string
	for _, loader := range v.Loaders {
		if loader != "" {
			loaders = append(loaders, regexp.QuoteMeta(loader))
		}
	}
	if len(loaders) == 0 {
		return number
	}

	tag := loaderTagRegexp(strings.Join(loaders, "|"))
	stripped := tag.ReplaceAllString(number, "${1}")
	if stripped == number {
		return number
	}
	if stripped = strings.Trim(stripped, versionNumberSeparators); stripped == "" {
		return number
	}
	return stripped
}

// versionNumberShape returns the text around and between the numbers of the release part of a version number, e.g.
// "mc-" for "mc1.21.1-6.0.9". The release part ends at '+' or at a dash not followed by a digit.
func versionNumberShape(number string) string {
	isDigit := func(r rune) bool { return r >= '0' && r <= '9' }
	for i := 0; i < len(number); i++ {
		if number[i] == '+' || (number[i] == '-' && i+1 < len(number) && !isDigit(rune(number[i+1]))) {
			number = number[:i]
			break
		}
	}
	return strings.Map(func(r rune) rune {
		if r == '.' || isDigit(r) {
			return -1
		}
		return r
	}, number)
}

func findLatestVersion(versions []*modrinthApi.Version, gameVersions []string, useFlexVer bool) *modrinthApi.Version {
	numbers := make(map[*modrinthApi.Version]string, len(versions))
	if useFlexVer {
		for _, v := range versions {
			numbers[v] = comparableVersionNumber(v)
		}
	}

	latestValidVersion := versions[0]
	bestGameVersion := core.HighestSliceIndex(gameVersions, versions[0].GameVersions)
	for _, v := range versions[1:] {
		gameVersionIdx := core.HighestSliceIndex(gameVersions, v.GameVersions)

		var compare int32
		if useFlexVer {
			compare = flexver.Compare(numbers[v], numbers[latestValidVersion])
		}

		if compare == 0 {
			// Prefer later specified game versions (main version specified last)
			compare = int32(gameVersionIdx - bestGameVersion)
		}
		if compare == 0 {
			compare = compareLoaderLists(latestValidVersion.Loaders, v.Loaders)
		}
		if compare == 0 {
			// Other comparisons are equal, compare date instead
			if publishedAt(v).After(publishedAt(latestValidVersion)) {
				compare = 1
			}
		}
		if compare > 0 {
			latestValidVersion = v
			bestGameVersion = gameVersionIdx
		}
	}

	return latestValidVersion
}

// publishedAt treats a version without a date as the oldest
func publishedAt(v *modrinthApi.Version) time.Time {
	if v.DatePublished == nil {
		return time.Time{}
	}
	return *v.DatePublished
}

// noVersionsError is a project having no usable version, as opposed to a failed lookup
type noVersionsError struct{ message string }

func (e noVersionsError) Error() string { return e.message }

// getLatestVersion finds the latest version compatible with the pack whose release type is at least as stable as
// releaseType (empty: the pack's default). With acceptFabric, a project with nothing for the pack's loader is looked up
// for Fabric, always after the pack's loader, and Fabric API itself is never taken.
func getLatestVersion(projectID string, name string, pack core.Pack, releaseType string, acceptFabric bool) (*modrinthApi.Version, error) {
	if releaseType == "" {
		releaseType = pack.GetReleaseType()
	}

	gameVersions, err := pack.GetSupportedMCVersions()
	if err != nil {
		return nil, err
	}
	var loaders []string
	if viper.GetString("datapack-folder") != "" {
		loaders = append(pack.GetLoaders(), withDatapackPathMRLoaders...)
	} else {
		loaders = append(pack.GetLoaders(), defaultMRLoaders...)
	}

	latest, err := latestVersionFor(projectID, name, gameVersions, loaders, releaseType)
	var noVersions noVersionsError
	if !acceptFabric || !errors.As(err, &noVersions) {
		return latest, err
	}

	if projectID == fabricAPIProjectID {
		return nil, errors.New("the pack has Forgified Fabric API, which takes the place of Fabric API, so Fabric API can't be added next to it")
	}
	fabric, fabricErr := latestVersionFor(projectID, name, gameVersions, []string{"fabric"}, releaseType)
	if errors.As(fabricErr, &noVersions) {
		// It has nothing for Fabric either, so why it has nothing for the pack's loader is what to say
		return nil, err
	}
	return fabric, fabricErr
}

// latestVersionFor finds the latest version for any of loaders; having none is a noVersionsError.
func latestVersionFor(projectID string, name string, gameVersions []string, loaders []string, releaseType string) (*modrinthApi.Version, error) {
	result, err := mrDefaultClient.Versions.ListVersions(projectID, modrinthApi.ListVersionsOptions{
		GameVersions: gameVersions,
		Loaders:      loaders,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to fetch latest version: %w", err)
	}
	if len(result) == 0 {
		// TODO: retry with datapack specified, to determine what the issue is? or just request all and filter afterwards
		return nil, noVersionsError{"no valid versions found\n\tUse the 'packwiz settings acceptable-versions' command to accept more game versions\n\tTo use datapacks, add a datapack loader mod and specify the datapack-folder option with the folder this mod loads datapacks from"}
	}

	result = filterVersionsByReleaseType(result, releaseType)
	if len(result) == 0 {
		return nil, noVersionsError{fmt.Sprintf("no versions found matching release type %q or more stable\n\tUse the 'packwiz settings release-type' command to change the pack default, or the --release-type flag to override it for this mod", releaseType)}
	}

	// TODO: option to always compare using flexver?
	// TODO: ask user which one to use?
	latest := findLatestVersion(result, gameVersions, false)
	if higher := findHigherNumbered(latest, result, gameVersions); higher != nil {
		notice.Warnf("Warning: using the newest version of %s, %s, although %s has a higher version number", ui.Printable(name), ui.Printable(describeVersion(latest)), ui.Printable(describeVersion(higher)))
	}

	return latest, nil
}

// findHigherNumbered returns the highest-numbered version if it is higher than latest, else nil. Only equally stable
// versions numbered the same way are compared, as FlexVer gives nonsense across formats.
func findHigherNumbered(latest *modrinthApi.Version, versions []*modrinthApi.Version, gameVersions []string) *modrinthApi.Version {
	latestNumber := comparableVersionNumber(latest)
	if latestNumber == "" {
		return nil
	}

	shape := versionNumberShape(latestNumber)
	peers := slices.DeleteFunc(filterVersionsByReleaseType(versions, versionReleaseType(latest)), func(v *modrinthApi.Version) bool {
		return versionNumberShape(comparableVersionNumber(v)) != shape
	})
	highest := findLatestVersion(peers, gameVersions, true)
	if highest == latest || flexver.Compare(comparableVersionNumber(highest), latestNumber) <= 0 {
		return nil
	}
	return highest
}

func describeVersion(v *modrinthApi.Version) string {
	description := versionNumberOf(v) + " (" + versionReleaseType(v)
	if v.DatePublished != nil {
		description += ", published " + v.DatePublished.Format("2006-01-02")
	}
	return description + ")"
}

func getSide(mod *modrinthApi.Project) string {
	server := mod.ServerSide != nil && shouldDownloadOnSide(*mod.ServerSide)
	client := mod.ClientSide != nil && shouldDownloadOnSide(*mod.ClientSide)

	if server && client {
		return core.UniversalSide
	} else if server {
		return core.ServerSide
	} else if client {
		return core.ClientSide
	} else {
		return ""
	}
}

func versionNumberOf(v *modrinthApi.Version) string {
	if v == nil || v.VersionNumber == nil {
		return ""
	}
	return *v.VersionNumber
}

func shouldDownloadOnSide(side string) bool {
	return side == "required" || side == "optional"
}

func getBestHash(v *modrinthApi.File) (string, string) {
	// Try preferred hashes first; SHA1 is required for Modrinth pack exporting, but
	// so is SHA512, so we can't win with the current one-hash format
	val, exists := v.Hashes["sha512"]
	if exists {
		return "sha512", val
	}
	val, exists = v.Hashes["sha256"]
	if exists {
		return "sha256", val
	}
	val, exists = v.Hashes["sha1"]
	if exists {
		return "sha1", val
	}
	val, exists = v.Hashes["murmur2"] // (not defined in Modrinth pack spec, use with caution)
	if exists {
		return "murmur2", val
	}

	// Fall back to the first format name, so the choice doesn't vary with map order.
	if len(v.Hashes) == 0 {
		return "", ""
	}
	keys := make([]string, 0, len(v.Hashes))
	for key := range v.Hashes {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys[0], v.Hashes[keys[0]]
}

// isPrimary reports whether f is marked primary; the field is nullable.
func isPrimary(f *modrinthApi.File) bool {
	return f != nil && f.Primary != nil && *f.Primary
}

func getInstalledProjectIDs(index *core.Index) []string {
	var installedProjects []string
	// Get modids of all mods
	mods, err := index.LoadAllMods()
	if err != nil {
		notice.Errorf("Failed to determine existing projects: %v", err)
	} else {
		for _, mod := range mods {
			data, ok := mod.GetParsedUpdateData("modrinth")
			if ok {
				updateData, ok := data.(mrUpdateData)
				if ok {
					if len(updateData.ProjectID) > 0 {
						installedProjects = append(installedProjects, updateData.ProjectID)
					}
				}
			}
		}
	}
	return installedProjects
}

// findInstalledMod returns the mod added from projectID, or nil. The metadata file's name can be anything, so it goes
// by project.
func findInstalledMod(index *core.Index, projectID string) (*core.Mod, error) {
	mods, err := index.LoadAllMods()
	if err != nil {
		return nil, fmt.Errorf("failed to check whether the project is already added: %w", err)
	}
	for _, mod := range mods {
		if data, ok := modrinthUpdateData(mod); ok && data.ProjectID == projectID {
			return mod, nil
		}
	}
	return nil, nil
}

func resolveVersion(project *modrinthApi.Project, version string) (*modrinthApi.Version, error) {
	// If it exists in the version list, it is already a version ID (and doesn't need querying further)
	if slices.Contains(project.Versions, version) {
		versionData, err := mrDefaultClient.Versions.Get(version)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch version %s: %w", version, err)
		}
		return versionData, nil
	}

	// Look up all versions
	// TODO: PR a version number filter to Modrinth?
	if project.ID == nil {
		return nil, errors.New("Modrinth returned a project without an ID")
	}
	versionsList, err := mrDefaultClient.Versions.ListVersions(*project.ID, modrinthApi.ListVersionsOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to fetch version list for %s: %w", *project.ID, err)
	}
	// Traverse in reverse order: Modrinth knossos always gives the oldest file precedence over having the version number path
	for i := len(versionsList) - 1; i >= 0; i-- {
		if versionNumberOf(versionsList[i]) == version {
			return versionsList[i], nil
		}
	}
	return nil, fmt.Errorf("unable to find version %s", version)
}

// buildDependencyList converts a version's dependencies to core.ModDependency, resolving version-only ones to project
// IDs.
func buildDependencyList(version *modrinthApi.Version) []core.ModDependency {
	if len(version.Dependencies) == 0 {
		return nil
	}

	var versionIDsToResolve []string
	for _, dep := range version.Dependencies {
		if dep != nil && dep.ProjectID == nil && dep.VersionID != nil {
			versionIDsToResolve = append(versionIDsToResolve, *dep.VersionID)
		}
	}

	resolvedProjectIDs := make(map[string]string)
	if len(versionIDsToResolve) > 0 {
		versions, err := mrDefaultClient.Versions.GetMultiple(versionIDsToResolve)
		if err != nil {
			notice.Warnf("Warning: failed to resolve dependency version IDs: %v", err)
		} else {
			for _, v := range versions {
				if v != nil && v.ID != nil && v.ProjectID != nil {
					resolvedProjectIDs[*v.ID] = *v.ProjectID
				}
			}
		}
	}

	var deps []core.ModDependency
	seen := make(map[string]bool)
	for _, dep := range version.Dependencies {
		if dep == nil {
			continue
		}
		var projectID string
		if dep.ProjectID != nil {
			projectID = *dep.ProjectID
		} else if dep.VersionID != nil {
			projectID = resolvedProjectIDs[*dep.VersionID]
		}
		if projectID == "" || seen[projectID] {
			continue
		}
		seen[projectID] = true

		// A dependency that doesn't say how it is needed isn't taken as required, as findDependencies doesn't either
		depType := "unknown"
		if dep.DependencyType != nil && *dep.DependencyType != "" {
			depType = *dep.DependencyType
		}

		deps = append(deps, core.ModDependency{
			ID:   projectID,
			Type: depType,
		})
	}
	return deps
}
