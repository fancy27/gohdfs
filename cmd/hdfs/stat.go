package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/fancy27/gohdfs"
	pb "github.com/fancy27/gohdfs/internal/protocol/hadoop_hdfs"
)

func stat(args []string) {
	format := "%y"
	paths := args

	// If first argument contains '%', treat it as a format string.
	if len(args) >= 2 && strings.Contains(args[0], "%") {
		format = args[0]
		paths = args[1:]
	}

	if len(paths) == 0 {
		fatalWithUsage()
	}

	expanded, client, err := getClientAndExpandedPaths(paths)
	if err != nil {
		fatal(err)
	}

	for _, p := range expanded {
		info, err := client.Stat(p)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			status = 1
			continue
		}

		fmt.Println(expandStatFormat(format, info.(*hdfs.FileInfo)))
	}
}

func expandStatFormat(format string, fi *hdfs.FileInfo) string {
	var b strings.Builder
	status := fi.Sys().(*hdfs.FileStatus)

	for i := 0; i < len(format); i++ {
		if format[i] == '%' && i+1 < len(format) {
			i++
			switch format[i] {
			case 'b':
				fmt.Fprint(&b, status.GetBlocksize())
			case 'g':
				fmt.Fprint(&b, fi.OwnerGroup())
			case 'n':
				fmt.Fprint(&b, fi.Name())
			case 'o', 'r':
				fmt.Fprint(&b, status.GetBlockReplication())
			case 'u':
				fmt.Fprint(&b, fi.Owner())
			case 'y':
				fmt.Fprint(&b, fi.ModTime().Format("2006-01-02 15:04:05"))
			case 'Y':
				fmt.Fprint(&b, fi.ModTime().Unix())
			case 'F':
				switch status.GetFileType() {
				case pb.HdfsFileStatusProto_IS_DIR:
					fmt.Fprint(&b, "directory")
				case pb.HdfsFileStatusProto_IS_SYMLINK:
					fmt.Fprint(&b, "symlink")
				default:
					fmt.Fprint(&b, "regular file")
				}
			case 'i':
				fmt.Fprint(&b, status.GetFileId())
			default:
				fmt.Fprintf(&b, "%%%c", format[i])
			}
		} else {
			b.WriteByte(format[i])
		}
	}

	return b.String()
}
