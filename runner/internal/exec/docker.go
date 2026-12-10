//go:build docker

package exec

// A docker-tagged binary must fail startup until this backend exists.
const Backend = "docker"
