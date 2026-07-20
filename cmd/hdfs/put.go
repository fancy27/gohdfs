package main

import (
	"io"
	"os"
	"path"
	"path/filepath"

	"github.com/fancy27/gohdfs"
)

func put(args []string, force bool) {
	if len(args) != 2 {
		fatalWithUsage()
	}

	dests, nn, err := normalizePaths(args[1:])
	if err != nil {
		fatal(err)
	}

	dest := dests[0]
	source, err := filepath.Abs(args[0])
	if err != nil {
		fatal(err)
	}

	client, err := getClient(nn)
	if err != nil {
		fatal(err)
	}

	if filepath.Base(source) == "-" {
		putFromStdin(client, dest, force)
	} else {
		putFromFile(client, source, dest, force)
	}
}

func putFromStdin(client *hdfs.Client, dest string, force bool) {
	// If the destination exists, regardless of what it is, bail out.
	existing, err := client.Stat(dest)
	if err == nil {
		if existing.IsDir() {
			fatal(&os.PathError{"put", dest, os.ErrExist})
		} else if force {
			err = client.Remove(dest)
			if err != nil {
				fatal(err)
			}
		} else {
			fatal(&os.PathError{"put", dest, os.ErrExist})
		}
	} else if !os.IsNotExist(err) {
		fatal(err)
	}

	mode := 0755 | os.ModeDir
	parentDir := filepath.Dir(dest)
	if parentDir != "." && parentDir != "/" {
		if err := client.MkdirAll(parentDir, mode); err != nil {
			fatal(err)
		}
	}

	writer, err := client.Create(dest)
	if err != nil {
		fatal(err)
	}

	_, err = io.Copy(writer, os.Stdin)
	if err != nil {
		writer.Close()
		fatal(err)
	}

	err = writer.Close()
	if err != nil {
		fatal(err)
	}
}

func putFromFile(client *hdfs.Client, source string, dest string, force bool) {
	// If the destination is an existing directory, place it inside. Otherwise,
	// the destination is really the parent directory, and we need to rename the
	// source directory as we copy.
	existing, err := client.Stat(dest)
	if err == nil {
		if existing.IsDir() {
			dest = path.Join(dest, filepath.Base(source))
		} else if force {
			err = client.Remove(dest)
			if err != nil {
				fatal(err)
			}
		} else {
			fatal(&os.PathError{"put", dest, os.ErrExist})
		}
	} else if !os.IsNotExist(err) {
		fatal(err)
	}

	mode := 0755 | os.ModeDir
	err = filepath.Walk(source, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(source, p)
		if err != nil {
			return err
		}

		fullDest := path.Join(dest, rel)
		if fi.IsDir() {
			err = client.Mkdir(fullDest, mode)
			if err != nil && !(force && os.IsExist(err)) {
				return err
			}
		} else {
			writer, err := client.Create(fullDest)
			if err != nil {
				if force && os.IsExist(err) {
					err = client.Remove(fullDest)
					if err != nil {
						return err
					}
					writer, err = client.Create(fullDest)
					if err != nil {
						return err
					}
				} else {
					return err
				}
			}

			reader, err := os.Open(p)
			if err != nil {
				writer.Close()
				return err
			}

			_, err = io.Copy(writer, reader)
			reader.Close()
			if err != nil {
				writer.Close()
				return err
			}

			err = writer.Close()
			if err != nil {
				return err
			}
		}

		return nil
	})

	if err != nil {
		fatal(err)
	}
}
