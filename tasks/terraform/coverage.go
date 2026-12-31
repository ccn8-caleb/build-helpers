package terraform

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
)

// coverageCmd is `bh terraform coverage`: [MeasureCoverage] in every
// directory [ModuleDirs] finds under the roots, then [ReportCoverage]. Any
// gap fails it.
func coverageCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "coverage [ROOT...]",
		Short: "Fail if a Terraform directory has no tests, or a validation rule no test that triggers it",
		Long: "Measure test coverage of Terraform configuration, which has no coverage tool of its own,\n" +
			"from the configuration and test files: no terraform, providers or network needed.\n\n" +
			"Every directory under the ROOTs (default: current directory) with .tf files is checked,\n" +
			"as validate-all finds them, for two things:\n\n" +
			"  Directory coverage   it has test files (*.tftest.hcl in it or in its tests folder).\n" +
			"  Validation coverage  every variable with validation blocks is named in expect_failures\n" +
			"                       by at least as many test runs as it has blocks.\n\n" +
			"Each directory is one line with its counts; one with gaps lists them. The totals come last,\n" +
			"and any gap fails the command. It doesn't measure what the tests assert, or read\n" +
			".tf.json or .tftest.json files.",
		Example: "  bh tf coverage\n" +
			"  bh tf coverage modules environments",
		Args:              cli.Args(cobra.ArbitraryArgs),
		ValidArgsFunction: completeDirs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				args = []string{"."}
			}
			var all []Coverage
			for _, root := range args {
				dirs, err := ModuleDirs(root)
				if err != nil {
					return cli.Failf("%v", err)
				}
				for _, dir := range dirs {
					c, err := MeasureCoverage(dir)
					if err != nil {
						return cli.Failf("%v", err)
					}
					all = append(all, c)
				}
			}
			if len(all) == 0 {
				return cli.Failf("no Terraform directories (.tf files) found in %s", strings.Join(args, ", "))
			}
			t := ReportCoverage(cmd.ErrOrStderr(), all)
			if t.Gaps > 0 {
				return cli.Failf("%s in coverage", plural(t.Gaps, "gap"))
			}
			return nil
		},
	}
}

// Coverage is what [MeasureCoverage] found in one Terraform directory.
type Coverage struct {
	Dir         string
	TestFiles   int          // *.tftest.hcl files in Dir and Dir/tests
	Runs        int          // run blocks in them
	Validations []Validation // variables with validation blocks, by name
}

// Validation is one variable's validation blocks, and how many test runs
// name it in expect_failures.
type Validation struct {
	Variable string
	Rules    int // validation blocks
	Runs     int // runs expecting var.<Variable> to fail
}

// Tested is how many of the variable's rules count as tested: one per run
// that expects it to fail, up to its number of rules.
func (v Validation) Tested() int { return min(v.Rules, v.Runs) }

// Tested reports whether the directory has test files.
func (c Coverage) Tested() bool { return c.TestFiles > 0 }

// Rules returns the directory's validation blocks and how many are tested.
func (c Coverage) Rules() (rules, tested int) {
	for _, v := range c.Validations {
		rules += v.Rules
		tested += v.Tested()
	}
	return rules, tested
}

// Gaps lists what the directory is missing, one line each: no tests, or a
// variable whose rules aren't all triggered by a test run.
func (c Coverage) Gaps() []string {
	var gaps []string
	if !c.Tested() {
		gaps = append(gaps, "no tests: add tests/*.tftest.hcl")
	}
	for _, v := range c.Validations {
		if v.Tested() < v.Rules {
			gaps = append(gaps, fmt.Sprintf("var.%s: %s, %s expecting it to fail",
				v.Variable, plural(v.Rules, "validation rule"), plural(v.Runs, "run")))
		}
	}
	return gaps
}

// MeasureCoverage reads dir's .tf files for variables with validation
// blocks, and the test files in dir and dir/tests for run blocks and the
// variables they name in expect_failures.
func MeasureCoverage(dir string) (Coverage, error) {
	c := Coverage{Dir: dir}
	rules := map[string]int{}
	tfFiles, _ := filepath.Glob(filepath.Join(dir, "*.tf"))
	for _, f := range tfFiles {
		body, err := parseHCL(f)
		if err != nil {
			return Coverage{}, err
		}
		for _, b := range body.Blocks {
			if b.Type != "variable" || len(b.Labels) != 1 {
				continue
			}
			for _, inner := range b.Body.Blocks {
				if inner.Type == "validation" {
					rules[b.Labels[0]]++
				}
			}
		}
	}

	expected := map[string]int{}
	var testFiles []string
	for _, d := range []string{dir, filepath.Join(dir, "tests")} {
		m, _ := filepath.Glob(filepath.Join(d, "*.tftest.hcl"))
		testFiles = append(testFiles, m...)
	}
	c.TestFiles = len(testFiles)
	for _, f := range testFiles {
		body, err := parseHCL(f)
		if err != nil {
			return Coverage{}, err
		}
		for _, b := range body.Blocks {
			if b.Type != "run" {
				continue
			}
			c.Runs++
			for v := range expectedVariables(b.Body) {
				expected[v]++
			}
		}
	}

	for name, n := range rules {
		c.Validations = append(c.Validations, Validation{Variable: name, Rules: n, Runs: expected[name]})
	}
	sort.Slice(c.Validations, func(i, j int) bool { return c.Validations[i].Variable < c.Validations[j].Variable })
	return c, nil
}

// expectedVariables returns the variables a run block names in
// expect_failures (var.<name>), each once.
func expectedVariables(run *hclsyntax.Body) map[string]bool {
	vars := map[string]bool{}
	attr, ok := run.Attributes["expect_failures"]
	if !ok {
		return vars
	}
	items, diags := hcl.ExprList(attr.Expr)
	if diags.HasErrors() {
		return vars
	}
	for _, item := range items {
		tr, diags := hcl.AbsTraversalForExpr(item)
		if diags.HasErrors() || len(tr) < 2 || tr.RootName() != "var" {
			continue
		}
		if a, ok := tr[1].(hcl.TraverseAttr); ok {
			vars[a.Name] = true
		}
	}
	return vars
}

// parseHCL parses a native-syntax HCL file (.tf or .tftest.hcl).
func parseHCL(path string) (*hclsyntax.Body, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	file, diags := hclsyntax.ParseConfig(src, path, hcl.InitialPos)
	if diags.HasErrors() {
		return nil, fmt.Errorf("%s: %s", path, diags.Error())
	}
	return file.Body.(*hclsyntax.Body), nil
}

// CoverageTotals are the counts across every directory [ReportCoverage]
// reported.
type CoverageTotals struct {
	Dirs, TestedDirs   int
	Rules, TestedRules int
	Gaps               int
}

// ReportCoverage writes a line per directory to w, with its gaps indented
// under it, then the totals, and returns the totals:
//
//	==> modules/aws/eks: ok (3 runs, 2 of 2 validation rules)
//	==> environments/azure: FAILED (0 runs)
//	    no tests: add tests/*.tftest.hcl
//	coverage: 1 of 2 directories tested, 2 of 2 validation rules tested
func ReportCoverage(w io.Writer, all []Coverage) CoverageTotals {
	var t CoverageTotals
	for _, c := range all {
		rules, tested := c.Rules()
		t.Dirs++
		t.Rules += rules
		t.TestedRules += tested
		if c.Tested() {
			t.TestedDirs++
		}
		note := plural(c.Runs, "run")
		if rules > 0 {
			note += fmt.Sprintf(", %d of %d validation rules", tested, rules)
		}
		gaps := c.Gaps()
		t.Gaps += len(gaps)
		if len(gaps) == 0 {
			fmt.Fprintf(w, "==> %s: ok (%s)\n", c.Dir, note)
			continue
		}
		fmt.Fprintf(w, "==> %s: FAILED (%s)\n", c.Dir, note)
		for _, g := range gaps {
			fmt.Fprintf(w, "    %s\n", g)
		}
	}
	fmt.Fprintf(w, "coverage: %d of %d directories tested, %d of %d validation rules tested\n",
		t.TestedDirs, t.Dirs, t.TestedRules, t.Rules)
	return t
}

// plural is n and word, with an s unless n is 1.
func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
