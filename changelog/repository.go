package changelog

import "errors"

// Repository is the version control a pack is released from. The git package implements it and sets OpenRepository.
type Repository interface {
	// Head is the hash of the current commit.
	Head() (string, error)
	// Log lists the commits made after since, oldest first, up to the current commit. An empty since means all of them.
	// It is an error if since isn't a commit in the repository.
	Log(since string) ([]Commit, error)
	// LastChangedIn is the hash of the last commit to change a file, given relative to the pack root, or "" if there
	// hasn't been one.
	LastChangedIn(file string) (string, error)
	// CheckCommitted fails if the pack can't be released as it is: uncommitted changes (the error says to run
	// "packwiz commit"), unrecognised files or unclaimed config files. It changes nothing.
	CheckCommitted() error
	// PendingCommits describes the commits "packwiz commit" would make, in order, without making any.
	PendingCommits() ([]Commit, error)
}

// ErrNoRepository is returned by OpenRepository when the pack isn't in a repository; the changelog is then made from the
// pack alone.
var ErrNoRepository = errors.New("the pack isn't in a repository")

// NoRepository is an error with the given reason that is ErrNoRepository, for OpenRepository to return.
func NoRepository(reason string) error {
	return noRepositoryError(reason)
}

type noRepositoryError string

func (e noRepositoryError) Error() string { return string(e) }

func (e noRepositoryError) Is(target error) bool { return target == ErrNoRepository }

// OpenRepository opens the repository the pack is in, or fails with an error that is ErrNoRepository if it isn't in one.
var OpenRepository = func() (Repository, error) {
	return nil, NoRepository("no version control has been set up for changelogs")
}
