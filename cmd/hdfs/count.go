package main

import (
	"fmt"
	"os"
	"text/tabwriter"
)

func count(args []string, showQuota, humanReadable bool) {
	if len(args) == 0 {
		fatalWithUsage()
	}

	expanded, client, err := getClientAndExpandedPaths(args)
	if err != nil {
		fatal(err)
	}

	tw := tabwriter.NewWriter(os.Stdout, 8, 8, 0, ' ', 0)
	defer tw.Flush()

	for _, p := range expanded {
		cs, err := client.GetContentSummary(p)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			status = 1
			continue
		}

		if showQuota {
			nameQuotaStr := formatQuota(cs.NameQuota())
			spaceQuotaStr := formatQuota(int(cs.SpaceQuota()))

			if humanReadable {
				fmt.Fprintf(tw, "%s \t%s \t%d \t%d \t%s \t%s\n",
					nameQuotaStr, spaceQuotaStr,
					cs.DirectoryCount(), cs.FileCount(),
					formatBytes(uint64(cs.Size())), p)
			} else {
				fmt.Fprintf(tw, "%s \t%s \t%d \t%d \t%d \t%s\n",
					nameQuotaStr, spaceQuotaStr,
					cs.DirectoryCount(), cs.FileCount(),
					cs.Size(), p)
			}
		} else {
			if humanReadable {
				fmt.Fprintf(tw, "%d \t%d \t%s \t%s\n",
					cs.DirectoryCount(), cs.FileCount(),
					formatBytes(uint64(cs.Size())), p)
			} else {
				fmt.Fprintf(tw, "%d \t%d \t%d \t%s\n",
					cs.DirectoryCount(), cs.FileCount(),
					cs.Size(), p)
			}
		}
	}
}

func formatQuota(q int) string {
	if q < 0 {
		return "none"
	}
	return fmt.Sprintf("%d", q)
}
