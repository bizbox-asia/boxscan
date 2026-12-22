//go:build !darwin

package scanner

import "errors"

func (s *Scanner) supportsFDTraversal() bool {
	return false
}

func (s *Scanner) enumerateTurboLeanFD(_ string, _ *scanRuntime, _ ScanOptions, _ ExcludeMatcher, _ bool) error {
	return errors.New("fd traversal not supported on this platform")
}
