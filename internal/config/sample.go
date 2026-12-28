package config

import _ "embed"

//go:embed sample.toml
var sample []byte

// Sample returns a commented sample config for 'dbx config generate': one
// PostgreSQL database on localhost:5432, and every other setting commented
// out with an example value and a line saying what it does.
func Sample() []byte {
	return append([]byte(nil), sample...)
}
