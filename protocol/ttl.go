package protocol

import "time"

/*
MaxTTL is the longest time to live a key may have. The limit keeps now + ttl
far away from overflowing.
*/
const MaxTTL = 100 * 365 * 24 * time.Hour

/*
NoTTL stands for "the key does not expire" where a duration is expected.
*/
const NoTTL time.Duration = -1

const maxTTLMillis = uint64(MaxTTL / time.Millisecond)

/*
@toMillis rounds up, so a positive duration never turns into 0, which means
"no TTL" on the wire.
*/
func toMillis(d time.Duration) uint64 {
	return uint64((d + time.Millisecond - 1) / time.Millisecond)
}

/*
@fromMillis clamps to just above MaxTTL: a huge value from the wire cannot
overflow time.Duration and still fails checkTTL.
*/
func fromMillis(ms uint64) time.Duration {
	return time.Duration(min(ms, maxTTLMillis+1)) * time.Millisecond
}

func checkTTL(ttl time.Duration) error {
	if ttl < 0 || ttl > MaxTTL {
		return newError(StatusBadRequest, "ttl must be from 0 to %s", MaxTTL)
	}

	return nil
}
