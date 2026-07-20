package main

import (
	"testing"
	"time"
	"unsafe"

	"github.com/fancy27/gohdfs"
	pb "github.com/fancy27/gohdfs/internal/protocol/hadoop_hdfs"
	"google.golang.org/protobuf/proto"
)

// shadow struct with identical memory layout as hdfs.FileInfo for test construction
type fileInfoShadow struct {
	name   string
	status *pb.HdfsFileStatusProto
}

func makeFileInfo(t testing.TB, name string, status *pb.HdfsFileStatusProto) *hdfs.FileInfo {
	t.Helper()
	s := &fileInfoShadow{name: name, status: status}
	return (*hdfs.FileInfo)(unsafe.Pointer(s))
}

func TestExpandStatFormat_AllSpecifiers(t *testing.T) {
	owner := "alice"
	group := "staff"
	modTimeMs := uint64(1700000000000) // 2023-11-14 22:13:20 UTC
	ft := pb.HdfsFileStatusProto_IS_FILE

	status := &pb.HdfsFileStatusProto{
		FileType:         &ft,
		Path:             []byte("/user/alice/foo.txt"),
		Length:           proto.Uint64(1024),
		Owner:            &owner,
		Group:            &group,
		ModificationTime: &modTimeMs,
		AccessTime:       &modTimeMs,
		BlockReplication: proto.Uint32(3),
		Blocksize:        proto.Uint64(134217728),
		FileId:           proto.Uint64(12345),
	}

	fi := makeFileInfo(t, "foo.txt", status)
	modTime := fi.ModTime()

	tests := []struct {
		format string
		want   string
	}{
		{"%b", "134217728"},
		{"%g", "staff"},
		{"%n", "foo.txt"},
		{"%o", "3"},
		{"%r", "3"},
		{"%u", "alice"},
		{"%y", modTime.Format("2006-01-02 15:04:05")},
		{"%Y", "1700000000"},
		{"%F", "regular file"},
		{"%i", "12345"},
	}

	for _, tt := range tests {
		t.Run(tt.format, func(t *testing.T) {
			got := expandStatFormat(tt.format, fi)
			if got != tt.want {
				t.Errorf("expandStatFormat(%q, fi) = %q, want %q", tt.format, got, tt.want)
			}
		})
	}
}

func TestExpandStatFormat_Directory(t *testing.T) {
	ft := pb.HdfsFileStatusProto_IS_DIR

	status := &pb.HdfsFileStatusProto{
		FileType: &ft,
		Path:     []byte("/user/alice/mydir"),
		Length:   proto.Uint64(0),
	}

	fi := makeFileInfo(t, "mydir", status)

	got := expandStatFormat("%F", fi)
	if got != "directory" {
		t.Errorf("expandStatFormat(%%F, dir) = %q, want %q", got, "directory")
	}
}

func TestExpandStatFormat_LiteralText(t *testing.T) {
	ft := pb.HdfsFileStatusProto_IS_FILE
	status := &pb.HdfsFileStatusProto{
		FileType: &ft,
		Path:     []byte("/test/file.txt"),
		Length:   proto.Uint64(100),
	}
	fi := makeFileInfo(t, "file.txt", status)

	got := expandStatFormat("prefix-%n-suffix", fi)
	want := "prefix-file.txt-suffix"
	if got != want {
		t.Errorf("expandStatFormat = %q, want %q", got, want)
	}
}

func TestExpandStatFormat_UnknownSpecifier(t *testing.T) {
	ft := pb.HdfsFileStatusProto_IS_FILE
	status := &pb.HdfsFileStatusProto{
		FileType: &ft,
		Path:     []byte("/test/file.txt"),
		Length:   proto.Uint64(100),
	}
	fi := makeFileInfo(t, "file.txt", status)

	got := expandStatFormat("%z", fi)
	want := "%z"
	if got != want {
		t.Errorf("expandStatFormat(%%z) = %q, want %q", got, want)
	}
}

func TestExpandStatFormat_EmptyFormat(t *testing.T) {
	ft := pb.HdfsFileStatusProto_IS_FILE
	status := &pb.HdfsFileStatusProto{
		FileType: &ft,
		Path:     []byte("/test/file.txt"),
		Length:   proto.Uint64(100),
	}
	fi := makeFileInfo(t, "file.txt", status)

	got := expandStatFormat("", fi)
	if got != "" {
		t.Errorf("expandStatFormat(empty) = %q, want %q", got, "")
	}
}

func TestExpandStatFormat_TrailingPercent(t *testing.T) {
	ft := pb.HdfsFileStatusProto_IS_FILE
	status := &pb.HdfsFileStatusProto{
		FileType: &ft,
		Path:     []byte("/test/file.txt"),
		Length:   proto.Uint64(100),
	}
	fi := makeFileInfo(t, "file.txt", status)

	got := expandStatFormat("%", fi)
	want := "%"
	if got != want {
		t.Errorf("expandStatFormat(trailing %%) = %q, want %q", got, want)
	}
}

func TestExpandStatFormat_MultipleSpecifiers(t *testing.T) {
	owner := "bob"
	group := "dev"
	modTimeMs := uint64(1609459200000) // 2021-01-01 00:00:00 UTC
	ft := pb.HdfsFileStatusProto_IS_FILE

	status := &pb.HdfsFileStatusProto{
		FileType:         &ft,
		Path:             []byte("/test/data.bin"),
		Length:           proto.Uint64(4096),
		Owner:            &owner,
		Group:            &group,
		ModificationTime: &modTimeMs,
	}
	fi := makeFileInfo(t, "data.bin", status)
	modTime := fi.ModTime()

	got := expandStatFormat("%u:%g %n %y", fi)
	want := "bob:dev data.bin " + modTime.Format("2006-01-02 15:04:05")
	if got != want {
		t.Errorf("expandStatFormat = %q, want %q", got, want)
	}
}

func TestExpandStatFormat_ModTimeAsTimestamp(t *testing.T) {
	modTimeMs := uint64(0)
	ft := pb.HdfsFileStatusProto_IS_FILE

	status := &pb.HdfsFileStatusProto{
		FileType:         &ft,
		Path:             []byte("/test/file.txt"),
		Length:           proto.Uint64(0),
		ModificationTime: &modTimeMs,
	}

	fi := makeFileInfo(t, "file.txt", status)

	got := expandStatFormat("%Y", fi)
	if got != "0" {
		t.Errorf("expandStatFormat(%%Y) for epoch = %q, want %q", got, "0")
	}
}

func TestExpandStatFormat_Symlink(t *testing.T) {
	ft := pb.HdfsFileStatusProto_IS_SYMLINK

	status := &pb.HdfsFileStatusProto{
		FileType: &ft,
		Path:     []byte("/test/link"),
		Symlink:  []byte("/test/target"),
	}

	fi := makeFileInfo(t, "link", status)

	got := expandStatFormat("%F", fi)
	if got != "symlink" {
		t.Errorf("expandStatFormat(%%F, symlink) = %q, want %q", got, "symlink")
	}
}

func TestExpandStatFormat_EmptyGroup(t *testing.T) {
	ft := pb.HdfsFileStatusProto_IS_FILE
	status := &pb.HdfsFileStatusProto{
		FileType: &ft,
		Path:     []byte("/test/f.txt"),
		Length:   proto.Uint64(0),
	}
	fi := makeFileInfo(t, "f.txt", status)

	got := expandStatFormat("%g", fi)
	if got != "" {
		t.Errorf("expandStatFormat(%%g) with no group = %q, want empty", got)
	}
}

func TestExpandStatFormat_ModTimeRoundtrip(t *testing.T) {
	now := time.Now()
	ms := uint64(now.UnixMilli())
	ft := pb.HdfsFileStatusProto_IS_FILE

	status := &pb.HdfsFileStatusProto{
		FileType:         &ft,
		Path:             []byte("/test/t.txt"),
		Length:           proto.Uint64(0),
		ModificationTime: &ms,
	}
	fi := makeFileInfo(t, "t.txt", status)

	expectedTime := time.Unix(0, int64(ms)*int64(time.Millisecond))
	got := expandStatFormat("%y", fi)
	expected := expectedTime.Format("2006-01-02 15:04:05")
	if got != expected {
		t.Errorf("expandStatFormat(%%y) = %q, want %q", got, expected)
	}
}

// Benchmark the format expansion
func BenchmarkExpandStatFormat(b *testing.B) {
	owner := "alice"
	group := "staff"
	modTimeMs := uint64(1700000000000)
	ft := pb.HdfsFileStatusProto_IS_FILE

	status := &pb.HdfsFileStatusProto{
		FileType:         &ft,
		Path:             []byte("/user/alice/foo.txt"),
		Length:           proto.Uint64(1024),
		Owner:            &owner,
		Group:            &group,
		ModificationTime: &modTimeMs,
		AccessTime:       &modTimeMs,
		BlockReplication: proto.Uint32(3),
		Blocksize:        proto.Uint64(134217728),
		FileId:           proto.Uint64(12345),
	}
	fi := makeFileInfo(b, "foo.txt", status)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		expandStatFormat("%u:%g %n %y %b %o", fi)
	}
}
