//go:build !unix

package codextrust

import "os"

// Do not connect where the ownership checks are unavailable.
func privateEndpoint(string, os.FileMode) bool { return false }
