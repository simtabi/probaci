# Go and Python

Run a project's checks from your own program. Both use the project's `.probaci.yml` and write the same records as `probaci run`. What a check demands is only in that file. The options are those of `probaci run`, so one that leaves jobs out or changes the reviewed configuration makes the run partial.

## Go

The package is `pkg/probaci` in the module `github.com/simtabi/probaci/src`.

```go
rep, err := probaci.Run(ctx, probaci.Options{Path: "../shop", Tier: "pre-commit"})
if err != nil {
	return err // no run: probaci.ExitCode(err) says why
}
for _, f := range rep.Failures {
	fmt.Println(f.Job, f.Message)
}
```

`Options` also takes `ConfigFile`, `Detect`, `NoContainer` and `Pull`. Your [own settings](../configuration.md) apply, as on the command line. `Options.Events` is called as jobs start, print and end. The module's version follows the releases; before 1.0 the package can change between them.

### Your own runners

`ServeRunners` does what `probaci runners up` does: it starts a runner for each job that waits for one of your [pools](../runners.md), until the context ends.

```go
err := probaci.ServeRunners(ctx, probaci.RunnerOptions{
	Pool:   "fast",          // every pool when empty
	Wait:   5 * time.Minute, // for running jobs, once ctx has ended; 0 waits until they are done
	Events: func(e probaci.RunnerEvent) { log.Println(e.Kind, e.Runner, e.Text) },
})
```

One can serve at a time on a computer, so it is refused while `probaci runners up` runs, and the other way round. `Pools` lists the pools. Connections and pools are made with the command or in the browser.

## Python

`src/python/probaci.py` is one file without dependencies, for Python 3.10 or later. Copy it into your project. It starts the `probaci` program, from `PATH` or `PROBACI_BIN`.

```python
import probaci

report = probaci.run("../shop", tier="pre-commit")
if not report.ok:
    for failure in report.failures:
        print(failure["job"], failure["message"])
```

`run()` also takes `config`, `detect`, `no_container` and `pull`. `detect()` and `failures()` return what those commands print with `--json` (the jobs of your workflows are under `github_workflows`), and `call()` runs any other one. `ProbaciError` means there was no run; its `exit_code` is one of the [exit codes](commands.md#exit-codes).

Programs in other languages can read `--json` ([schemas](schemas.md)) or use the MCP server ([Agents](../agents.md)).

---

[← Docs index](../../README.md#documentation)
