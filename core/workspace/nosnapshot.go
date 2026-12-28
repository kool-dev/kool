//go:build !linux

package workspace

func subvolumeID(string) string    { return "" }
func snapshot(string, string) bool { return false }
func destroySnapshot(string) bool  { return false }
