package engine

/*
command is one operation on a Store.
Commands are values, not closures, so that a journal can record them and replay them later.
*/
type command interface {
	apply(s *Store) result
}

/*
result holds the outcome of any command; each command fills only its fields.
*/
type result struct {
	value []byte
	found bool
	count int
}

type getCmd struct {
	key string
}

type setCmd struct {
	key   string
	value []byte
}

type delCmd struct {
	keys []string
}

type existsCmd struct {
	keys []string
}

func (c getCmd) apply(s *Store) result {
	value, found := s.Get(c.key)

	return result{
		value: value,
		found: found,
	}
}

func (c setCmd) apply(s *Store) result {
	s.Set(c.key, c.value)

	return result{}
}

func (c delCmd) apply(s *Store) result {
	n := 0

	for _, key := range c.keys {
		if s.Del(key) {
			n++
		}
	}

	return result{
		count: n,
	}
}

/*
@apply counts a repeated key each time.
*/
func (c existsCmd) apply(s *Store) result {
	n := 0

	for _, key := range c.keys {
		if s.Exists(key) {
			n++
		}
	}

	return result{
		count: n,
	}
}
