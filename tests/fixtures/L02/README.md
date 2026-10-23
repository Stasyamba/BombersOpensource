# L02 synthetic acceptance-evidence fixtures

These documents test only the future L02 evidence validator and compact report
builder. They are synthetic fixtures: they do not report a browser run, a
load run, a device measurement, or a completed gameplay scenario.

Every fixture follows `contracts/acceptance/l02-reporting-v1.md`. Its
`expected.report` is an independent acceptance expectation for the future
implementation. Incompatible histogram series and duplicate or missing-provenance
records are validation inputs; raw `diagnostic_runs` never add normalized
counts. The current declaration-only CLI returns `unimplemented`, so
the unittest command is intentionally RED until L02-C replaces that stub.
