//go:build !unix

package secure

// Restrict does nothing where there is no process umask. Vole's supported
// platforms are Unix; this exists so the command builds elsewhere.
func Restrict() {}
