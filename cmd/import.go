package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"go.uber.org/fx"

	financeusecase "github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/importer/adapter/in/cli"
	"github.com/maxjkfc/maxos/app/importer/domain/model"
	"github.com/maxjkfc/maxos/app/importer/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/config"
)

func newImportCmd() *cobra.Command {
	mozeCmd := &cobra.Command{
		Use:   "moze",
		Short: "Import a MOZE export: plan, apply, confirm month by month, verify",
	}
	mozeCmd.AddCommand(newImportPlanCmd(), newImportApplyCmd(), newImportConfirmCmd(), newImportVerifyCmd(), newImportStatusCmd(), newImportVoidCmd(), newImportRetireCmd())

	root := &cobra.Command{
		Use:   "import",
		Short: "Bring the data of another app into the ledger, as drafts",
	}
	root.AddCommand(mozeCmd)
	return root
}

// importFiles are the flags that say where the files of an import are.
type importFiles struct {
	export, mapping, rates string
}

func (f *importFiles) bind(c *cobra.Command) {
	c.Flags().StringVar(&f.export, "file", "", "the MOZE CSV export (default: the newest MOZE_*.csv of the import directory)")
	c.Flags().StringVar(&f.mapping, "mapping", "", "the mapping file (default: mapping.yaml of the import directory)")
	c.Flags().StringVar(&f.rates, "rates", "", "the rates file (default: rates.csv of the import directory)")
}

// resolve fills in what the flags leave out: the mapping and the rates are in the
// import directory (MAXOS_MOZE_DIR), and so is the export, the newest MOZE_*.csv of it.
func (f importFiles) resolve() (usecase.Files, error) {
	files := usecase.Files{Export: f.export, Mapping: f.mapping, Rates: f.rates}
	dir, err := config.MozeDir()
	if err != nil {
		return files, err
	}
	if files.Mapping == "" {
		files.Mapping = filepath.Join(dir, "mapping.yaml")
	}
	if files.Rates == "" {
		files.Rates = filepath.Join(dir, "rates.csv")
	}
	if files.Export == "" {
		exports, err := filepath.Glob(filepath.Join(dir, "MOZE_*.csv"))
		if err != nil || len(exports) == 0 {
			return files, fmt.Errorf("沒有給 --file，%s 裡也沒有 MOZE_*.csv（要換資料夾，設定 %s）", dir, config.MozeDirVariable)
		}
		sort.Strings(exports)
		files.Export = exports[len(exports)-1]
	}
	return files, nil
}

func newImportPlanCmd() *cobra.Command {
	var files importFiles
	var report string
	c := &cobra.Command{
		Use:   "plan",
		Short: "Work out what the export comes to in the ledger, add the entries the mapping lacks to it, and write the report; touches no database",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			resolved, err := files.resolve()
			if err != nil {
				return err
			}
			var plan usecase.Plan
			if err := fx.New(fx.NopLogger, ImporterModule(), fx.Populate(&plan)).Err(); err != nil {
				return err
			}
			out, err := plan.Plan(cmd.Context(), usecase.PlanInput{Files: resolved})
			if err != nil {
				return cli.Refusal(cmd.OutOrStdout(), err)
			}
			if report == "" {
				return cli.RenderPlan(cmd.OutOrStdout(), out)
			}
			f, err := os.OpenFile(report, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
			if err != nil {
				return fmt.Errorf("寫報告失敗：%w", err)
			}
			if err := cli.RenderPlan(f, out); err != nil {
				_ = f.Close()
				return fmt.Errorf("寫報告失敗：%w", err)
			}
			if err := f.Close(); err != nil {
				return fmt.Errorf("寫報告失敗：%w", err)
			}
			return cli.RenderPlanSummary(cmd.OutOrStdout(), out, report)
		},
	}
	files.bind(c)
	c.Flags().StringVar(&report, "out", "", "write the report to this file and print only its summary")
	return c
}

// importDeps are the use cases of the commands that work on the ledger.
type importDeps struct {
	fx.In

	Apply   usecase.Apply
	Confirm usecase.Confirm
	Verify  usecase.Verify
	Status  usecase.Status
	Void    usecase.Void

	Retire       financeusecase.RetireImport
	Retirement   financeusecase.GetImportRetirement
	Transactions financeusecase.ListTransactions
}

// inUse refuses a command that changes the ledger once the import is retired, and only
// then says that its files were not found (noFiles): an owner who has stopped using MOZE
// may have no export any more, and is to be told why the command does nothing, not that
// a file is missing.
func inUse(ctx context.Context, w io.Writer, uc importDeps, noFiles error) error {
	at, err := uc.Retirement.GetImportRetirement(ctx)
	if err != nil {
		return err
	}
	if at != nil {
		return cli.Refusal(w, usecase.ErrRetired)
	}
	return noFiles
}

// retiredNote says, above what verify and status print, that the import is retired: what
// they find different may be what the tools changed since, and what they say to run does
// nothing any more.
func retiredNote(ctx context.Context, w io.Writer, uc importDeps) error {
	at, err := uc.Retirement.GetImportRetirement(ctx)
	if err != nil || at == nil {
		return err
	}
	_, err = fmt.Fprintf(w, "匯入已在 %s 停用。下面與匯出不同的地方，可能是之後用工具改的（改名的帳戶、作廢或補記的交易）；apply、confirm、void 不再執行，下面要你執行它們的建議不用理會。\n\n",
		at.Local().Format(time.DateOnly))
	return err
}

// importDrafts counts the drafts the import left: those that no inbox item was noted
// from, a plan of instalments once.
func importDrafts(ctx context.Context, uc importDeps) (int, error) {
	n := 0
	for offset := 0; ; {
		page, err := uc.Transactions.ListTransactions(ctx, financeusecase.ListTransactionsInput{
			Status: "draft", ExcludePlanPeriods: true, Limit: financeusecase.MaxListLimit, Offset: offset,
		})
		if err != nil {
			return 0, err
		}
		for _, t := range page.Transactions {
			if t.InboxItemID == nil {
				n++
			}
		}
		if !page.HasMore {
			return n, nil
		}
		offset += len(page.Transactions)
	}
}

// newImportRetireCmd is the command the owner stops using the import with. It needs no
// file: it says what retiring does, and does it with --yes.
func newImportRetireCmd() *cobra.Command {
	var yes, withDrafts bool
	c := &cobra.Command{
		Use:   "retire",
		Short: "Stop using the import for good: apply, confirm and void then do nothing, and the tools may change what the import recorded",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runImport(cmd, func(ctx context.Context, w io.Writer, uc importDeps) error {
				at, err := uc.Retirement.GetImportRetirement(ctx)
				if err != nil {
					return err
				}
				if at != nil {
					_, err := fmt.Fprintf(w, "匯入已經在 %s 停用，沒有再動什麼。\n", at.Local().Format(time.DateOnly))
					return err
				}
				drafts, err := importDrafts(ctx, uc)
				if err != nil {
					return err
				}
				left := ""
				if drafts > 0 {
					left = fmt.Sprintf("帳本裡還有 %d 筆匯入的草稿沒有確認。停用之後它們要用工具確認或捨棄，而那幾個月 MOZE 的餘額調整不會再對帳：要的話先 confirm 那幾個月（status 的「草稿」與「待對帳」兩欄）。\n", drafts)
				}
				if yes && drafts > 0 && !withDrafts {
					if _, err := fmt.Fprint(w, left); err != nil {
						return err
					}
					return errors.New("還有匯入的草稿，什麼都沒有動。先 confirm 那幾個月；不要它們的餘額調整，就加上 --with-drafts 再執行一次")
				}
				if !yes {
					_, err := fmt.Fprint(w, "停用匯入之後：\n"+
						"- apply、confirm、void 不再執行；plan、status、verify 還能看。\n"+
						"- AI 的工具可以確認、捨棄匯入的草稿，作廢匯入的交易，也可以把有匯入交易的帳戶改名或封存。匯入的分期計畫與期初餘額不能用工具作廢或捨棄：工具記不回來。\n"+
						"- 不能復原：工具改過匯入的交易與帳戶名稱之後，匯入認不出自己記的東西，再匯入會重複。\n"+
						"要匯入的月份都要先 apply 並 confirm 完再停用：MOZE 的餘額調整是 confirm 的時候才對帳的；停用之後還沒進帳本的只能用工具或手機一筆一筆記。\n"+
						left+
						"什麼都沒有動。確定要停用，加上 --yes 再執行一次（還有匯入的草稿時要再加 --with-drafts）。\n")
					return err
				}
				out, err := uc.Retire.RetireImport(ctx)
				if err != nil {
					return err
				}
				if drafts > 0 {
					left = fmt.Sprintf("還有 %d 筆匯入的草稿：用工具確認或捨棄。那幾個月 MOZE 的餘額調整不會再做，餘額不對的帳戶用工具對帳。\n", drafts)
				}
				_, err = fmt.Fprintf(w, "匯入已停用（%s）。\n%s", out.RetiredAt.Local().Format(time.DateOnly), left)
				return err
			})
		},
	}
	c.Flags().BoolVar(&yes, "yes", false, "retire the import; without it nothing is changed. It cannot be undone")
	c.Flags().BoolVar(&withDrafts, "with-drafts", false, "retire it though drafts of the import are left, whose months are then never reconciled with MOZE's balance adjustments")
	return c
}

// runImport runs one of the commands that work on the ledger: it puts the app together
// with the database, and runs work once the database has been reached. The error the
// work returns is the error of the command, as it is, not one that Fx wraps.
func runImport(cmd *cobra.Command, work func(ctx context.Context, w io.Writer, uc importDeps) error) error {
	cfg, err := config.Load(false)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var workErr error
	app := fx.New(
		fx.Supply(cfg),
		InfraModule(),
		CatalogModule(),
		FinanceModule(),
		ImporterModule(),
		fx.Invoke(func(lc fx.Lifecycle, uc importDeps) {
			lc.Append(fx.Hook{OnStart: func(ctx context.Context) error {
				workErr = work(ctx, cmd.OutOrStdout(), uc)
				return nil
			}})
		}),
	)
	if err := runOnce(ctx, app); err != nil {
		return err
	}
	return workErr
}

// refuse says why a command that has read the mapping stopped: what is odd in the
// mapping first, since it is true whatever came after, and then the refusal.
func refuse(w io.Writer, warnings []model.Warning, err error) error {
	if werr := cli.RenderWarnings(w, warnings); werr != nil {
		return werr
	}
	return cli.Refusal(w, err)
}

// confirmedOrphans counts the orphans that are confirmed: they count toward the
// balances, and the user voids them.
func confirmedOrphans(orphans []usecase.Orphan) int {
	n := 0
	for _, o := range orphans {
		if o.Confirmed() {
			n++
		}
	}
	return n
}

func newImportApplyCmd() *cobra.Command {
	var files importFiles
	c := &cobra.Command{
		Use:   "apply",
		Short: "Make the reference data and record every row that can be as a draft; running it again adds nothing, and what the plan says differently since is brought up to date",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			resolved, noFiles := files.resolve()
			return runImport(cmd, func(ctx context.Context, w io.Writer, uc importDeps) error {
				if err := inUse(ctx, w, uc, noFiles); err != nil {
					return err
				}
				out, err := uc.Apply.Apply(ctx, usecase.ApplyInput{Files: resolved})
				if err != nil {
					return refuse(w, out.Warnings, err)
				}
				if err := cli.RenderApply(w, out); err != nil {
					return err
				}
				switch {
				case len(out.Failed) > 0:
					return fmt.Errorf("有 %d 個單位被帳本拒收", len(out.Failed))
				case len(out.Stale) > 0:
					return fmt.Errorf("有 %d 筆已確認的交易與對照不同：作廢它們，再執行一次 apply", len(out.Stale))
				case len(out.Orphans) > 0:
					return fmt.Errorf("有 %d 筆已確認的交易在匯出裡找不到對應的列：作廢它們，再執行一次 apply", len(out.Orphans))
				}
				return nil
			})
		},
	}
	files.bind(c)
	return c
}

func newImportConfirmCmd() *cobra.Command {
	var files importFiles
	var month string
	c := &cobra.Command{
		Use:   "confirm",
		Short: "Confirm the drafts of one month in date order, reconcile its MOZE balance adjustments, and compare the balances",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := time.Parse("2006-01", month); err != nil {
				return errors.New("--month 要寫成 YYYY-MM，例如 2025-03")
			}
			resolved, noFiles := files.resolve()
			return runImport(cmd, func(ctx context.Context, w io.Writer, uc importDeps) error {
				if err := inUse(ctx, w, uc, noFiles); err != nil {
					return err
				}
				out, err := uc.Confirm.Confirm(ctx, usecase.ConfirmInput{Files: resolved, Month: month})
				if err != nil {
					return refuse(w, out.Warnings, err)
				}
				if err := cli.RenderConfirm(w, out); err != nil {
					return err
				}
				blocked := 0
				for _, a := range out.Adjustments {
					if a.State == usecase.AdjustmentBlocked {
						blocked++
					}
				}
				switch {
				case blocked > 0:
					return fmt.Errorf("有 %d 筆對帳被擋下：先確認或捨棄那些帳戶上其他的草稿，再執行一次 confirm", blocked)
				case out.Check.Unexplained() > 0:
					return fmt.Errorf("有 %d 個帳戶與標的的餘額與 CSV 不符，而且沒有東西能說明", out.Check.Unexplained())
				}
				return nil
			})
		},
	}
	files.bind(c)
	c.Flags().StringVar(&month, "month", "", "the month to confirm, like 2025-03")
	_ = c.MarkFlagRequired("month")
	return c
}

func newImportVerifyCmd() *cobra.Command {
	var files importFiles
	c := &cobra.Command{
		Use:   "verify",
		Short: "Compare the balances of every confirmed month with the export; fails on a difference nothing explains, and on a confirmed transaction that is not what the plan says",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			resolved, err := files.resolve()
			if err != nil {
				return err
			}
			return runImport(cmd, func(ctx context.Context, w io.Writer, uc importDeps) error {
				if err := retiredNote(ctx, w, uc); err != nil {
					return err
				}
				out, err := uc.Verify.Verify(ctx, usecase.VerifyInput{Files: resolved})
				if err != nil {
					return refuse(w, out.Warnings, err)
				}
				if err := cli.RenderVerify(w, out); err != nil {
					return err
				}
				switch {
				case len(out.Stale) > 0:
					return fmt.Errorf("有 %d 筆已確認的交易與對照不同：作廢它們，執行 apply，再確認", len(out.Stale))
				case confirmedOrphans(out.Orphans) > 0:
					return fmt.Errorf("有 %d 筆已確認的交易在匯出裡找不到對應的列：作廢它們，再執行 apply 與 confirm", confirmedOrphans(out.Orphans))
				case out.Unexplained > 0:
					return fmt.Errorf("有 %d 個帳戶與標的的餘額與 CSV 不符，而且沒有東西能說明", out.Unexplained)
				}
				return nil
			})
		},
	}
	files.bind(c)
	return c
}

func newImportVoidCmd() *cobra.Command {
	var files importFiles
	var yes int
	var beforeExport, afterExport bool
	c := &cobra.Command{
		Use:   "void",
		Short: "List the confirmed transactions of the import that the other commands say to void; with --yes and how many they are, void them",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			resolved, noFiles := files.resolve()
			return runImport(cmd, func(ctx context.Context, w io.Writer, uc importDeps) error {
				if err := inUse(ctx, w, uc, noFiles); err != nil {
					return err
				}
				out, err := uc.Void.Void(ctx, usecase.VoidInput{Files: resolved, Expected: yes, BeforeExport: beforeExport, AfterExport: afterExport})
				if err != nil && out.Voided+out.Discarded == 0 {
					return refuse(w, out.Warnings, err)
				}
				if rerr := cli.RenderVoid(w, out); rerr != nil {
					return rerr
				}
				if err != nil {
					return cli.Refusal(w, err)
				}
				return nil
			})
		},
	}
	files.bind(c)
	c.Flags().IntVar(&yes, "yes", 0, "void what is listed, which is this many; without it nothing is changed. A void cannot be undone")
	c.Flags().BoolVar(&beforeExport, "before-export", false, "the first rows were deleted in MOZE, and the export is whole: take back what the ledger has before it")
	c.Flags().BoolVar(&afterExport, "after-export", false, "the last rows were deleted in MOZE, and the export is the newest: take back what the ledger has after it")
	return c
}

func newImportStatusCmd() *cobra.Command {
	var files importFiles
	c := &cobra.Command{
		Use:   "status",
		Short: "Show, for each month, the drafts, the confirmed, the rows left out and the balance adjustments still to reconcile",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			resolved, err := files.resolve()
			if err != nil {
				return err
			}
			return runImport(cmd, func(ctx context.Context, w io.Writer, uc importDeps) error {
				if err := retiredNote(ctx, w, uc); err != nil {
					return err
				}
				out, err := uc.Status.Status(ctx, usecase.StatusInput{Files: resolved})
				if err != nil {
					return refuse(w, out.Warnings, err)
				}
				return cli.RenderStatus(w, out)
			})
		},
	}
	files.bind(c)
	return c
}
