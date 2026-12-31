//go:build !windows

package main

// Fora do Windows os testes gravam o blob localmente. O executável publicado usa DPAPI.
func protectSecret(plain []byte) ([]byte, error) {
	out := make([]byte, len(plain))
	copy(out, plain)
	return out, nil
}

func unprotectSecret(sealed []byte) ([]byte, error) {
	out := make([]byte, len(sealed))
	copy(out, sealed)
	return out, nil
}
