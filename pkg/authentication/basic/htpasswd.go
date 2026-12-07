package basic

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/oauth2-proxy/oauth2-proxy/v7/pkg/logger"
	"github.com/oauth2-proxy/oauth2-proxy/v7/pkg/watcher"
	"golang.org/x/crypto/bcrypt"
)

// htpasswdMap represents the structure of an htpasswd file.
// Passwords must be generated with -B for bcrypt.
type htpasswdMap struct {
	users map[string]string
	rwm   sync.RWMutex
}

// NewHTPasswdValidator constructs an httpasswd based validator from the file
// at the path given.
func NewHTPasswdValidator(path string) (Validator, error) {
	h := &htpasswdMap{}

	if err := h.loadHTPasswdFile(path); err != nil {
		return nil, fmt.Errorf("could not load htpasswd file: %v", err)
	}

	if err := watcher.WatchFileForUpdates(path, nil, func() {
		err := h.loadHTPasswdFile(path)
		if err != nil {
			logger.Errorf("%v: no changes were made to the current htpasswd map", err)
		}
	}); err != nil {
		return nil, fmt.Errorf("could not watch htpasswd file: %v", err)
	}

	return h, nil
}

// loadHTPasswdFile loads htpasswd entries from an io.Reader (an opened file) into a htpasswdMap.
func (h *htpasswdMap) loadHTPasswdFile(filename string) error {
	// We allow HTPasswd location via config options
	r, err := os.Open(filename) // #nosec G304
	if err != nil {
		return fmt.Errorf("could not open htpasswd file: %v", err)
	}
	defer func(c io.Closer) {
		cerr := c.Close()
		if cerr != nil {
			logger.Fatalf("error closing the htpasswd file: %v", cerr)
		}
	}(r)

	csvReader := csv.NewReader(r)
	csvReader.Comma = ':'
	csvReader.Comment = '#'
	csvReader.TrimLeadingSpace = true

	records, err := csvReader.ReadAll()
	if err != nil {
		return fmt.Errorf("could not read htpasswd file: %v", err)
	}

	updated, err := createHtpasswdMap(records)
	if err != nil {
		return fmt.Errorf("htpasswd entries error: %v", err)
	}

	h.rwm.Lock()
	h.users = updated.users
	h.rwm.Unlock()

	return nil
}

// createHtpasswdMap constructs an htpasswdMap from the given records
func createHtpasswdMap(records [][]string) (*htpasswdMap, error) {
	h := &htpasswdMap{users: make(map[string]string)}
	var invalidRecords, invalidEntries []string
	for _, record := range records {
		// If a record is invalid or malformed don't panic with index out of range,
		// return a formatted error.
		lr := len(record)
		switch {
		case lr == 2:
			user, hash := record[0], record[1]
			if !isBcryptEntry(hash) {
				invalidEntries = append(invalidEntries, user)
				continue
			}
			h.users[user] = hash
		case lr == 1, lr > 2:
			invalidRecords = append(invalidRecords, record[0])
		}
	}

	if len(invalidRecords) > 0 {
		return h, fmt.Errorf("invalid htpasswd record(s) %+q", invalidRecords)
	}

	if len(invalidEntries) > 0 {
		return h, fmt.Errorf("invalid htpasswd entries for users %+q: recreate entries with htpasswd -B (bcrypt)", invalidEntries)
	}

	if len(h.users) == 0 {
		return nil, fmt.Errorf("could not construct htpasswdMap: htpasswd file doesn't contain a single valid user entry")
	}

	return h, nil
}

func isBcryptEntry(hash string) bool {
	return len(hash) > 5 && (strings.HasPrefix(hash, "$2b$") ||
		strings.HasPrefix(hash, "$2y$") || strings.HasPrefix(hash, "$2x$") ||
		strings.HasPrefix(hash, "$2a$"))
}

// GetUsers return a "thread safe" copy of the internal user list
func (h *htpasswdMap) GetUsers() map[string]interface{} {
	h.rwm.RLock()
	defer h.rwm.RUnlock()
	newUserList := make(map[string]interface{}, len(h.users))
	for key, value := range h.users {
		newUserList[key] = value
	}
	return newUserList
}

// Validate checks a users password against the htpasswd entries
func (h *htpasswdMap) Validate(user string, password string) bool {
	h.rwm.RLock()
	hash, exists := h.users[user]
	h.rwm.RUnlock()
	return exists && bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}
