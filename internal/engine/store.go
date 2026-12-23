/*
Package engine holds the data and runs commands on it one at a time.
It knows nothing about networking or the wire protocol.
*/

package engine

/*
Store is the keyspace. It is not safe for concurrent use: Engine owns it and
touches it from a single goroutine.

Values are never modified in place, so a value returned by Get stays valid
after the key is overwritten or deleted.
*/
type Store struct {
	data map[string][]byte
}

func NewStore() *Store {
	return &Store{data: make(map[string][]byte)}
}

func (s *Store) Get(key string) ([]byte, bool) {
	value, ok := s.data[key]

	return value, ok
}

/*
@Set keeps value without copying it. The caller must not modify it afterwards.
*/
func (s *Store) Set(key string, value []byte) {
	s.data[key] = value
}

/*
@Del removes key and reports whether it existed.
*/
func (s *Store) Del(key string) bool {
	if _, ok := s.data[key]; !ok {
		return false
	}

	delete(s.data, key)

	return true
}

func (s *Store) Exists(key string) bool {
	_, ok := s.data[key]

	return ok
}
