package cmd

import (
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"

	"github.com/caarlos0/log"
	"github.com/fatih/color"
	"github.com/marcosnils/bin/pkg/assets"
	"github.com/marcosnils/bin/pkg/config"
	"github.com/marcosnils/bin/pkg/providers"
	"github.com/spf13/cobra"
)

type ensureCmd struct {
	cmd  *cobra.Command
	jobs int
}

func newEnsureCmd() *ensureCmd {
	root := &ensureCmd{}
	// nolint: dupl
	cmd := &cobra.Command{
		Use:           "ensure [binary_path]...",
		Aliases:       []string{"e"},
		Short:         "Ensures that all binaries listed in the configuration are present",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateJobs(root.jobs); err != nil {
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

			toInstall := []*config.Binary{}
			for _, p := range slices.Sorted(maps.Keys(binsToProcess)) {
				binCfg := binsToProcess[p]
				ep := os.ExpandEnv(binCfg.Path)
				_, err := os.Stat(ep)

				if err == nil {
					f, err := os.Open(ep)
					if err != nil {
						return err
					}

					h := sha256.New()
					_, err = io.Copy(h, f)
					f.Close()
					if err != nil {
						return err
					}

					if fmt.Sprintf("%x", h.Sum(nil)) == binCfg.Hash {
						continue
					}

					log.Infof("%s hash does not match with config's, re-installing", ep)

				} else if !os.IsNotExist(err) {
					continue
				}
				toInstall = append(toInstall, binCfg)
			}

			// Progress bars of parallel downloads would overwrite each other
			if len(toInstall) > 1 && root.jobs > 1 {
				assets.SetProgressBar(false)
				defer assets.SetProgressBar(true)
			}

			// TODO: code smell here, this pretty much does
			// the same thing as install logic. Refactor to
			// use the same code in both places
			return runJobs(len(toInstall), root.jobs, func(i int) error {
				binCfg := toInstall[i]
				p, err := providers.New(binCfg.URL, binCfg.Provider)
				if err != nil {
					return err
				}
				log.Debugf("Using provider '%s' for '%s'", p.GetID(), binCfg.URL)

				pResult, err := p.Fetch(&providers.FetchOpts{
					Version:            binCfg.Version,
					PackageName:        binCfg.RemoteName,
					PackagePath:        binCfg.PackagePath,
					PreviousAsset:      binCfg.SelectedAsset,
					PreviousVersion:    binCfg.Version,
					AutoSelectPrevious: true,
				})
				if err != nil {
					return err
				}

				hash, err := saveToDisk(pResult, os.ExpandEnv(binCfg.Path), true)
				if err != nil {
					return fmt.Errorf("error installing binary: %w", err)
				}

				err = config.UpsertBinary(&config.Binary{
					RemoteName:    pResult.Name,
					Path:          binCfg.Path,
					Version:       pResult.Version,
					Hash:          fmt.Sprintf("%x", hash),
					URL:           binCfg.URL,
					Provider:      p.GetID(),
					PackagePath:   pResult.PackagePath,
					SelectedAsset: pResult.SelectedAsset,
					Pinned:        binCfg.Pinned,
				})
				if err != nil {
					return err
				}
				log.Infof("Done ensuring %s to %s", os.ExpandEnv(binCfg.Path), color.GreenString(binCfg.Version))
				return nil
			})
		},
	}

	root.cmd = cmd
	addJobsFlag(root.cmd, &root.jobs)
	return root
}
