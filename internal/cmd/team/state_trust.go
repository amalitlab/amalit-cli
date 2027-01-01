package team

import (
	"os"

	"github.com/amalitlab/amalit-cli/v2/internal/bindingcache"
)

// The binding cache's trust judgement lives in internal/bindingcache, the one reader every command that reads a worker's binding
// goes through (cli#4771); this file is team's use of it.

// teamBindingLimit bounds a binding file read: it names ids and PR numbers, never more than this.
const teamBindingLimit = 1 << 20

// cacheEuid is os.Geteuid; a test in this package replaces it to stand for "the cache is owned by someone else", which a non-root
// test cannot arrange with chown (cli#4763). Unexported: nothing outside the package can change whose cache is trusted (cli#4765).
//
// The owner is compared with the EFFECTIVE uid. A process that runs as root, or as a service user other than the worker's own,
// therefore refuses a worker user's cache: to it the cache is another user's.
var cacheEuid = os.Geteuid

func cacheReader() bindingcache.Reader {
	return bindingcache.Reader{UID: func() int { return cacheEuid() }}
}

// checkPlainCacheTrust judges a plain directory's binding cache by path BEFORE anything in it is believed (cli#4763): not a link,
// owned by the caller and, strict (a read), not writable by group or others. A bind passes strict false and repairs a mode itself
// (secureCacheDir), but still refuses a link or another owner.
func checkPlainCacheTrust(dir string, strict bool) error {
	return cacheReader().CheckPlain(dir, strict)
}

// readTrustedPlainBinding reads a plain directory's binding file and judges what it opened, not the path it named (see
// bindingcache.Reader.ReadPlain). A file that is not there is os.ErrNotExist.
func readTrustedPlainBinding(dir string, strict bool) ([]byte, error) {
	return cacheReader().ReadPlain(dir, bindingFileName, strict, teamBindingLimit)
}

// readBindingRegular reads a worktree's binding file, refusing, rather than waiting on, anything that is not a regular file
// (cli#4769). Not a security boundary: the git dir is the same user's and git guards it.
func readBindingRegular(path string) ([]byte, error) {
	return bindingcache.ReadRegular(path, teamBindingLimit, false)
}
