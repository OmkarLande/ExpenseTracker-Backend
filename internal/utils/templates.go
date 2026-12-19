package utils

import "embed"

// Templates is baked into the binary: the Docker image ships only the binaries, so reading
// internal/utils/templates from disk failed in production and no reset email was ever sent.
//
//go:embed templates/*.html
var Templates embed.FS
