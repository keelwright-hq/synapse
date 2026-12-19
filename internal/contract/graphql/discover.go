package graphql

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/keelwright-hq/synapse/internal/parse"
)

// Candidate extensions that may contain GraphQL SDL documents.
var candidateExts = map[string]struct{}{
	".graphql":  {},
	".gql":      {},
	".graphqls": {},
}

// ListSpecFiles walks root and returns absolute paths of GraphQL SDL schema docs.
// Directories named in ignoreDirNames are skipped (defaults match parse.DefaultIgnoreDirNames).
func ListSpecFiles(root string, ignoreDirNames []string, include ...string) ([]string, error) {
	var files []string
	err := parse.WalkFilesUnder(root, include, ignoreDirNames, func(path string, d fs.DirEntry) error {
		ext := strings.ToLower(filepath.Ext(path))
		if _, ok := candidateExts[ext]; !ok {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return nil // skip unreadable
		}
		var header [8192]byte
		n, _ := f.Read(header[:])
		_ = f.Close()
		if n == 0 || !LooksLikeGraphQL(header[:n]) {
			return nil
		}
		files = append(files, path)
		return nil
	})
	return files, err
}
