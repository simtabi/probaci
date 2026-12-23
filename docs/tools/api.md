# Go and Python

Run a project's checks from your own program. Both use the project's `.local-ci.yml` and write the same records as `local-ci run`. What a check demands is only in that file. The options are those of `local-ci run`, so one that leaves jobs out or changes the reviewed configuration makes the run partial.

## Go

The package is `pkg/localci` in the module `github.com/simtabi/local-ci/src`.

```go
rep, err := localci.Run(ctx, localci.Options{Path: "../shop", Tier: "pre-commit"})
if err != nil {
	return err // no run: localci.ExitCode(err) says why
}
for _, f := range rep.Failures {
	fmt.Println(f.Job, f.Message)
}
```

`Options` also takes `ConfigFile`, `Detect`, `NoContainer` and `Pull`. Your [own settings](../configuration.md) apply, as on the command line. `Options.Events` is called as jobs start, print and end. The module's version follows the releases; before 1.0 the package can change between them.

## Python

`src/python/local_ci.py` is one file without dependencies, for Python 3.10 or later. Copy it into your project. It starts the `local-ci` program, from `PATH` or `LOCAL_CI_BIN`.

```python
import local_ci

report = local_ci.run("../shop", tier="pre-commit")
if not report.ok:
    for failure in report.failures:
        print(failure["job"], failure["message"])
```

`run()` also takes `config`, `detect`, `no_container` and `pull`. `detect()` and `failures()` return what those commands print with `--json` (the jobs of your workflows are under `github_workflows`), and `call()` runs any other one. `LocalCIError` means there was no run; its `exit_code` is one of the [exit codes](commands.md#exit-codes).

Programs in other languages can read `--json` ([schemas](schemas.md)) or use the MCP server ([Agents](../agents.md)).

---

[← Docs index](../../README.md#documentation)
