//go:build race

package testkit_test

// The race detector makes everything several times slower.
const raceEnabled = true
