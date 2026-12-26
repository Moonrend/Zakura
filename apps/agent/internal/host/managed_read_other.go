//go:build !unix

package host

import "os"

const managedOpenFlags = os.O_RDONLY
