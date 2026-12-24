//go:build race

package compute

// raceEnabled is true when the tests run under the race detector, which slows evaluation severalfold.
const raceEnabled = true
