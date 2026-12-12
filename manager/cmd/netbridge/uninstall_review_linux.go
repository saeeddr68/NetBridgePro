//go:build linux

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type reviewedUninstallPlan struct {
	Paths    []string
	Units    []string
	Retained []string
	Legacy   universalPlan
	Complete bool
}

var approvedUninstallPlan *reviewedUninstallPlan

func init() {
	uninstallPreview = reviewUninstall
}

func reviewUnique(items []string) []string {
	seen := make(map[string]bool)
	var result []string

	for _, item := range items {
		if !seen[item] {
			seen[item] = true
			result = append(result, item)
		}
	}

	sort.Strings(result)
	return result
}

func reviewAddPath(
	paths *[]string,
	path string,
) error {
	_, err := os.Lstat(path)

	if os.IsNotExist(err) {
		return nil
	}

	if err != nil {
		return err
	}

	if err := universalSafeTree(path); err != nil {
		return err
	}

	*paths = append(*paths, path)
	return nil
}

func buildReviewedUninstall(
	complete bool,
) (reviewedUninstallPlan, error) {
	var p reviewedUninstallPlan
	p.Complete = complete

	if os.Geteuid() != 0 {
		return p, fmt.Errorf("root required")
	}

	layout := nativeLinuxLayout()

	legacy, err := universalBuildPlan()
	if err != nil {
		return p, err
	}

	p.Legacy = legacy
	p.Retained = append(p.Retained, legacy.Retained...)

	for _, path := range legacy.Paths {
		if complete ||
			path == universalProductionConfig ||
			path == universalProductionFragment {
			p.Paths = append(p.Paths, path)
		} else {
			p.Retained = append(p.Retained, path)
		}
	}

	p.Units = append(p.Units, legacy.Units...)

	paths := []string{
		layout.ConfigDir,
		layout.UnitPath,
		layout.UnitPath + ".d",
	}

	owned, err := rc3621JournalOwned()
	if err != nil {
		return p, err
	}

	if owned {
		paths = append(paths, rc3621JournalConfig)
	}

	if complete {
		paths = append(
			paths,
			layout.CorePath,
			"/var/lib/netbridge",
		)

		managers, err := rc35ManagerPaths()
		if err != nil {
			return p, err
		}

		paths = append(paths, managers...)

		// Manager binaries are approved individually.
		// Never add their parent directories to removal paths.
	}

	entries, err := os.ReadDir("/var/lib")
	if err != nil {
		return p, err
	}

	for _, entry := range entries {
		if rc34Workspace.MatchString(entry.Name()) {
			paths = append(
				paths,
				filepath.Join("/var/lib", entry.Name()),
			)
		}
	}

	for _, path := range paths {
		if err := reviewAddPath(&p.Paths, path); err != nil {
			return p, err
		}
	}

	if err := rc36CheckManifest(io.Discard, layout); err != nil {
		return p, err
	}

	main, err := rc34Fields(nativeServiceName)
	if err != nil {
		return p, err
	}

	if main["LoadState"] != "not-found" {
		if main["FragmentPath"] != layout.UnitPath ||
			!strings.Contains(
				main["ExecStart"],
				"path="+layout.CorePath+" ;",
			) {
			return p, fmt.Errorf("unverified Native service")
		}

		p.Units = append(p.Units, nativeServiceName)
	}

	workers, err := rc34Workers()
	if err != nil {
		return p, err
	}

	for _, unit := range workers {
		state, err := rc34Fields(unit)
		if err != nil {
			return p, err
		}

		if !strings.Contains(
			state["ExecStart"],
			" pairing-worker /var/lib/netbridge-setup.",
		) {
			return p, fmt.Errorf("unverified worker: %s", unit)
		}

		p.Units = append(p.Units, unit)
	}

	if err := uninstallControlInventory(&p); err != nil {
		return p, err
	}

	p.Paths = reviewUnique(p.Paths)
	p.Units = reviewUnique(p.Units)
	p.Retained = reviewUnique(p.Retained)

	return p, nil
}

func reviewedPlanIdentity(
	p reviewedUninstallPlan,
) (string, error) {
	var result strings.Builder

	fmt.Fprintln(&result, p.Complete)

	for _, unit := range p.Units {
		state, err := rc34Fields(unit)
		if err != nil {
			return "", err
		}

		fmt.Fprintln(
			&result,
			unit,
			state["LoadState"],
			state["FragmentPath"],
			state["ExecStart"],
		)
	}

	for _, path := range p.Paths {
		err := filepath.WalkDir(
			path,
			func(
				name string,
				entry os.DirEntry,
				err error,
			) error {
				if err != nil {
					return err
				}

				info, err := entry.Info()
				if err != nil {
					return err
				}

				fmt.Fprintln(
					&result,
					name,
					info.Mode(),
					info.Size(),
					info.ModTime().UnixNano(),
				)

				if info.Mode().IsRegular() {
					hash, err := fileDigest(name)
					if err != nil {
						return err
					}
					fmt.Fprintln(&result, hash)
				}

				return nil
			},
		)

		if err != nil {
			return "", err
		}
	}

	return result.String(), nil
}

var approvedUninstallIdentity string

func reviewUninstall(
	out io.Writer,
	complete bool,
) error {
	if complete {
		return completePreview(out)
	}
	approvedUninstallPlan = nil
	approvedUninstallIdentity = ""
	finalPreviewSnapshot = nil

	p, err := buildReviewedUninstall(complete)
	if err != nil {
		return err
	}

	identity, err := reviewedPlanIdentity(p)
	if err != nil {
		return err
	}

	fmt.Fprintln(out, "\n=== UNINSTALL PREVIEW ===")

	for _, unit := range p.Units {
		fmt.Fprintln(out, "[STOP]", unit)
	}

	for _, path := range p.Paths {
		fmt.Fprintln(out, "[REMOVE]", path)
	}

	for _, path := range p.Retained {
		found := false

		for _, target := range p.Paths {
			if path == target ||
				strings.HasPrefix(path, target+"/") {
				found = true
				break
			}
		}

		if !found {
			fmt.Fprintln(out, "[RETAINED]", path)
		}
	}

	fmt.Fprintf(
		out,
		"Services: %d | Removal paths: %d\n",
		len(p.Units),
		len(p.Paths),
	)

	var total int64
	seen := make(map[string]bool)

	for _, root := range p.Paths {
		err := filepath.WalkDir(root, func(
			path string,
			entry os.DirEntry,
			err error,
		) error {
			if err != nil {
				return err
			}

			if seen[path] {
				return nil
			}
			seen[path] = true

			info, err := entry.Info()
			if err != nil {
				return err
			}

			if info.Mode().IsRegular() {
				total += info.Size()
			}

			return nil
		})

		if err != nil {
			return err
		}
	}

	fmt.Fprintf(out, "Total file size: %.2f MiB\n",
		float64(total)/1048576)

	fmt.Fprintln(out, "\n=== CONDITIONAL RUNTIME CLEANUP ===")
	fmt.Fprintln(out, "[CLEANUP IF SAFE] /run/netbridge-control/control.sock")
	fmt.Fprintln(out, "[CLEANUP IF SAFE] /run/netbridge-control")
	fmt.Fprintln(out, "[CLEANUP IF SAFE] /run/netbridge-telemetry/core.sock")
	fmt.Fprintln(out, "[CLEANUP IF SAFE] /run/netbridge-telemetry")
	fmt.Fprintln(out, "[RETAINED] /var/lib/netbridge-operation")
	fmt.Fprintln(out, "[RETAINED] Active sockets, lock files and unknown objects")
	fmt.Fprintln(out, "[RETAINED] Accounts without verified ownership")
	fmt.Fprintln(out, "Runtime cleanup runs only after service removal.")
	fmt.Fprintln(out, "No automatic backup.")
	fmt.Fprintln(out, "Xray, Nginx and SSH are excluded.")

	snapshot, err := finalUninstallSnapshot(p.Paths)
	if err != nil {
		return err
	}

	finalPreviewSnapshot = snapshot

	fmt.Fprintf(out, "Approved filesystem entries: %d\n", len(snapshot))

	finalReportLegacyAccounts(out)

	approvedUninstallPlan = &p
	approvedUninstallIdentity = identity

	return nil
}

func executeReviewedUninstall(
	out io.Writer,
	complete bool,
) error {
	if complete {
		return completeExecute(out)
	}
	approved := approvedUninstallPlan
	identity := approvedUninstallIdentity
	snapshot := finalPreviewSnapshot
	finalPreviewSnapshot = nil

	approvedUninstallPlan = nil
	approvedUninstallIdentity = ""

	if approved == nil ||
		approved.Complete != complete {
		return fmt.Errorf("approved inventory required")
	}

	before, err := universalProtectedState()
	if err != nil {
		return err
	}

	layout := nativeLinuxLayout()

	err = nativeWithInstallLock(
		layout.LockPath,
		func() error {
			current, err := buildReviewedUninstall(complete)
			if err != nil {
				return err
			}

			currentIdentity, err := reviewedPlanIdentity(current)
			if err != nil {
				return err
			}

			if identity != currentIdentity {
				return fmt.Errorf(
					"inventory changed; rescan required",
				)
			}

			if snapshot == nil {
				return fmt.Errorf("approved filesystem snapshot missing")
			}

			fresh, err := finalUninstallSnapshot(current.Paths)
			if err != nil {
				return err
			}

			if !finalUninstallEqual(snapshot, fresh) {
				return fmt.Errorf("filesystem inventory changed; rescan required")
			}

			if finalActiveSnapshot != nil {
				return fmt.Errorf("removal guard already active")
			}

			finalActiveSnapshot = snapshot
			defer func() {
				finalActiveSnapshot = nil
			}()

			if err := uninstallControlExecute(out, current); err != nil {
				return err
			}

			// Remove only verified Legacy resources.
			// No new recovery archive is created.

			for _, unit := range current.Legacy.Units {
				if _, err := rc34System("stop", unit); err != nil {
					return err
				}

				state, err := rc34Fields(unit)
				if err != nil {
					return err
				}

				if state["MainPID"] != "0" ||
					state["ControlPID"] != "0" ||
					(state["ActiveState"] != "inactive" &&
						state["ActiveState"] != "failed") {
					return fmt.Errorf(
						"shutdown unconfirmed: %s",
						unit,
					)
				}

				if _, err := rc34System("disable", unit); err != nil {
					return err
				}

				fmt.Fprintln(out, "[PASS] Stopped:", unit)
			}

			for _, path := range current.Legacy.Paths {
				if !complete &&
					path != universalProductionConfig &&
					path != universalProductionFragment {
					continue
				}

				if err := universalSafeTree(path); err != nil {
					return err
				}

				if err := rc36RemoveCounted(out, path); err != nil {
					return err
				}
			}

			if _, err := rc34System("daemon-reload"); err != nil {
				return err
			}

			for _, unit := range current.Legacy.Units {
				state, err := rc34Fields(unit)
				if err != nil {
					return err
				}

				if state["LoadState"] != "not-found" {
					return fmt.Errorf(
						"legacy service remains: %s",
						unit,
					)
				}
			}

			if err := rc34RemoveNativeLocked(out, complete); err != nil {
				return fmt.Errorf("Native cleanup: %w", err)
			}

			return nil
		},
	)

	if err != nil {
		return err
	}

	after, err := universalProtectedState()
	if err != nil {
		return err
	}

	if before != after {
		return fmt.Errorf("protected service state changed")
	}

	for _, path := range approved.Paths {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return fmt.Errorf(
				"removal not confirmed: %s",
				path,
			)
		}
	}

	fmt.Fprintln(out, "[PASS] Protected services unchanged")
	fmt.Fprintln(out, "[PASS] Approved removal paths absent")
	fmt.Fprintln(out, "[INFO] Recovery backups and unknown files retained")

	return nil
}
