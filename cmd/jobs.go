package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"
)

const defaultJobs = 5

func addJobsFlag(cmd *cobra.Command, jobs *int) {
	cmd.Flags().IntVarP(jobs, "jobs", "j", defaultJobs, "Number of binaries to process in parallel")
}

func validateJobs(jobs int) error {
	if jobs < 1 {
		return fmt.Errorf("--jobs must be at least 1, got %d", jobs)
	}
	return nil
}

// runJobs calls fn(i) for i in [0, n) with at most jobs calls running at
// once. Once a call fails no new calls start, and after the running ones
// finish the error of the lowest failing index is returned.
func runJobs(n, jobs int, fn func(i int) error) error {
	g, ctx := errgroup.WithContext(context.Background())
	g.SetLimit(jobs)
	errs := make([]error, n)
	for i := range n {
		if ctx.Err() != nil {
			break
		}
		g.Go(func() error {
			// g.Go waits for a free slot, during which a call may have failed
			if ctx.Err() != nil {
				return nil
			}
			errs[i] = fn(i)
			return errs[i]
		})
	}
	_ = g.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
