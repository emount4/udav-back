package service

import (
	"strconv"
	"time"
)

type Config struct {
	key        string
	rating     int
	accessTTL  time.Duration
	sessionTTL time.Duration
}

func MustLoadConfig(get func(string) string) Config {
	key := get("TOKEN_SIGNING_KEY")
	if key == "" {
		return Config{}
	}
	if len(key) < 32 {
		panic("TOKEN_SIGNING_KEY must be at least 32 bytes")
	}
	rating, err := strconv.ParseInt(get("AUTH_GUEST_RATING"), 10, 32)
	if err != nil || rating < 0 {
		panic("AUTH_GUEST_RATING must be a non-negative integer")
	}
	accessTTL := mustDuration(get, "AUTH_ACCESS_TTL")
	sessionTTL := mustDuration(get, "AUTH_SESSION_TTL")
	if accessTTL >= sessionTTL {
		panic("AUTH_ACCESS_TTL must be shorter than AUTH_SESSION_TTL")
	}
	return Config{key: key, rating: int(rating), accessTTL: accessTTL, sessionTTL: sessionTTL}
}

func (c Config) Enabled() bool { return c.key != "" }

func mustDuration(get func(string) string, name string) time.Duration {
	duration, err := time.ParseDuration(get(name))
	if err != nil || duration < time.Second || duration%time.Second != 0 {
		panic(name + " must be a positive duration in whole seconds")
	}
	return duration
}
