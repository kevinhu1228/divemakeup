//go:build !unix && !windows

package launcher

func isPlatformDiskFullErrno(error) bool {
	return false
}
