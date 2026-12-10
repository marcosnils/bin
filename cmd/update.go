package cmd

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/caarlos0/log"
	"github.com/fatih/color"
	"github.com/hashicorp/go-version"
	"github.com/marcosnils/bin/pkg/config"
	"github.com/marcosnils/bin/pkg/progress"
	"github.com/marcosnils/bin/pkg/prompt"
	"github.com/marcosnils/bin/pkg/providers"
	"github.com/spf13/cobra"
)

type updateCmd struct {
	cmd  *cobra.Command
	opts updateOpts
}

type updateOpts struct {
	yesToUpdate     bool
	dryRun          bool
	all             bool
	skipPathCheck   bool
	continueOnError bool
	exclude         []string
	jobs            int
}

type updateInfo struct{ version, url string }

func newUpdateCmd() *updateCmd {
	root := &updateCmd{}
	// nolint: dupl
	cmd := &cobra.Command{
		Use:           "update [binary_path]",
		Aliases:       []string{"u"},
		Short:         "Updates one or multiple binaries managed by bin",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			// TODO add support to update from a specific URL.
			// This allows to update binares from a repo that contains
			// multiple tags for different binaries

			if err := validateJobs(root.opts.jobs); err != nil {
				return err
			}

			cfg := config.Get()
			binsToProcess := map[string]*config.Binary{}

			// Update specific binaries
			if len(args) > 0 {
				for _, a := range args {
					bin, err := getBinPath(a)
					if err != nil {
						return err
					}
					binsToProcess[bin] = cfg.Bins[bin]
				}
			} else {
				binsToProcess = cfg.Bins
			}

			excluded := map[string]bool{}
			for _, e := range root.opts.exclude {
				bin, err := getBinPath(e)
				if err != nil {
					return err
				}
				excluded[bin] = true
			}

			toCheck := []*config.Binary{}
			for _, p := range slices.Sorted(maps.Keys(binsToProcess)) {
				if excluded[p] {
					log.Infof("%s is excluded from updates", p)
					continue
				}
				if cfg.Bins[p].Pinned {
					log.Infof("%s is a pinned binary", p)
					continue
				}
				toCheck = append(toCheck, binsToProcess[p])
			}

			latest := make([]*updateInfo, len(toCheck))
			checkErrs := make([]error, len(toCheck))
			rows := progress.NewRows()
			slots := rows.Slots(min(root.opts.jobs, len(toCheck)))
			checks := rows.Counter("Checking for updates", len(toCheck))
			// The checks run from a pool without an identity of their own, so
			// each one takes a slot to show its name in and gives it back.
			free := make(chan int, len(slots))
			for i := range slots {
				free <- i
			}
			err := runJobs(len(toCheck), root.opts.jobs, func(i int) error {
				b := toCheck[i]
				slot := <-free
				slots[slot].Set(filepath.Base(b.Path))
				defer func() {
					slots[slot].Clear()
					free <- slot
				}()
				defer checks.Increment()
				p, err := providers.New(b.URL, b.Provider)
				if err != nil {
					return err
				}
				log.Debugf("Using provider '%s' for '%s'", p.GetID(), b.URL)
				if s, ok := p.(providers.BinaryPathSetter); ok {
					s.SetBinaryPath(os.ExpandEnv(b.Path))
				}
				latest[i], err = getLatestVersion(b, p)
				if err != nil && root.opts.continueOnError {
					checkErrs[i] = fmt.Errorf("Error while getting latest version of %v: %v", b.Path, err)
					return nil
				}
				return err
			})
			rows.Wait()
			if err != nil {
				return err
			}

			type update struct {
				info *updateInfo
				bin  *config.Binary
			}
			toUpdate := []update{}
			updateFailures := []error{}
			for i, b := range toCheck {
				if checkErrs[i] != nil {
					updateFailures = append(updateFailures, checkErrs[i])
				}
				if ui := latest[i]; ui != nil {
					log.Infof("%s %s -> %s (%s)", b.Path, color.YellowString(b.Version), color.GreenString(ui.version), ui.url)
					toUpdate = append(toUpdate, update{ui, b})
				}
			}

			if len(toUpdate) == 0 && len(updateFailures) == 0 {
				log.Infof("All binaries are up to date")
				return nil
			}

			if root.opts.dryRun {
				return wrapErrorWithCode(fmt.Errorf("Updates found, exit (dry-run mode)."), 3, "")
			}

			if len(toUpdate) > 0 && !root.opts.yesToUpdate {
				for _, err := range updateFailures {
					log.Warnf("%v", err)
				}
				updateFailures = nil

				err := prompt.Confirm("Do you want to continue?")
				if err != nil {
					return err
				}
			}

			// TODO	:S code smell here, this pretty much does
			// the same thing as install logic. Refactor to
			// use the same code in both places
			for _, u := range toUpdate {
				ui, b := u.info, u.bin
				p, err := providers.New(ui.url, b.Provider)
				if err != nil {
					return err
				}
				log.Debugf("Using provider '%s' for '%s'", p.GetID(), ui.url)

				pResult, err := p.Fetch(&providers.FetchOpts{All: root.opts.all, PackagePath: b.PackagePath, SkipPatchCheck: root.opts.skipPathCheck, PackageName: b.RemoteName, PreviousAsset: b.SelectedAsset, PreviousVersion: b.Version, AutoSelectPrevious: !root.opts.all})
				if err != nil {
					if root.opts.continueOnError {
						updateFailures = append(updateFailures, fmt.Errorf("Error while fetching %v: %w", ui.url, err))
						continue
					}
					return err
				}

				hash, err := saveToDisk(pResult, b.Path, true)
				if err != nil {
					return fmt.Errorf("error installing binary: %w", err)
				}

				err = config.UpsertBinary(&config.Binary{
					RemoteName:    pResult.Name,
					Path:          b.Path,
					Version:       pResult.Version,
					Hash:          fmt.Sprintf("%x", hash),
					URL:           ui.url,
					Provider:      p.GetID(),
					PackagePath:   pResult.PackagePath,
					SelectedAsset: pResult.SelectedAsset,
				})
				if err != nil {
					return err
				}

				log.Infof("Done updating %s to %s", os.ExpandEnv(b.Path), color.GreenString(ui.version))
			}
			for _, err := range updateFailures {
				log.Warnf("%v", err)
			}
			// TODO: Return wrapping error with specific exit code if len(updateFailures) > 0?
			return nil
		},
	}

	root.cmd = cmd
	root.cmd.Flags().BoolVarP(&root.opts.dryRun, "dry-run", "", false, "Only show status, don't prompt for update")
	root.cmd.Flags().BoolVarP(&root.opts.yesToUpdate, "yes", "y", false, "Assume yes to update prompt")
	root.cmd.Flags().BoolVarP(&root.opts.all, "all", "a", false, "Show all possible download options (skip scoring & filtering)")
	root.cmd.Flags().BoolVarP(&root.opts.skipPathCheck, "skip-path-check", "p", false, "Skips path checking when looking into packages")
	root.cmd.Flags().BoolVarP(&root.opts.continueOnError, "continue-on-error", "c", false, "Continues to update next package if an error is encountered")
	addJobsFlag(root.cmd, &root.opts.jobs)
	root.cmd.Flags().StringSliceVarP(&root.opts.exclude, "exclude", "x", nil, "Exclude binaries from the update (can be repeated)")
	return root
}

func getLatestVersion(b *config.Binary, p providers.Provider) (*updateInfo, error) {
	log.Debugf("Checking updates for %s", b.Path)
	v, u, err := p.GetLatestVersion()
	if err != nil {
		return nil, fmt.Errorf("Error checking updates for %s, %w", b.Path, err)
	}

	if b.Version == v {
		return nil, nil
	}

	bSemver, bSemverErr := version.NewVersion(b.Version)
	vSemver, vSemverErr := version.NewVersion(v)
	if bSemverErr == nil && vSemverErr == nil && vSemver.LessThanOrEqual(bSemver) {
		return nil, nil
	}

	log.Debugf("Found new version %s for %s at %s", v, b.Path, u)
	return &updateInfo{v, u}, nil
}
