package workspace

import "testing"

func TestMountInfo(t *testing.T) {
	const parent = "1 0 8:1 / / rw - ext4 /dev/sda1 rw\n"
	for _, mount := range []string{`/a\040b`, `/a\040b/inner`, `/a\040b/inner/file`} {
		if checkMountInfo("/a b", parent+"2 1 8:1 /other "+mount+" rw - ext4 /dev/sda1 rw\n") == nil {
			t.Fatal("missed same-device mount", mount)
		}
	}
	if err := checkMountInfo("/a", parent+"2 1 8:1 /other /abc rw - ext4 /dev/sda1 rw\n"); err != nil {
		t.Fatal(err)
	}
}
