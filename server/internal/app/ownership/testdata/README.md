# S09 ownership test boundary

The unit suite supplies a manually advanced clock and a controlled external
probe through package-private test seams. They model only the owner monitor:
they are never world callbacks, never part of `ReadyState`, and never an
alternate production ownership implementation.

Integration tests use the `integration`-only `IntegrationHooks` declaration to
put a public barrier immediately before a real generation transaction. The
test then observes PostgreSQL lock blocking; it does not infer ownership from a
sleep or from a copied D03 fence.
