package build

import "regexp"

// RepoURL is the project's GitHub repository.
const RepoURL = "https://github.com/jcrussell/solvent-streets"

// releaseVersion matches a build of a release tag (v0.4.1). A development
// build's version (v0.4.1-532-gb5bbc142, v0.4.1-dirty, dev) does not, and
// its docs links point at main.
var releaseVersion = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// RepoRef is the git ref that links into the repository use for a build of
// version: the release tag, so a release links the docs it was built from,
// or main otherwise.
func RepoRef(version string) string {
	if releaseVersion.MatchString(version) {
		return version
	}
	return "main"
}
