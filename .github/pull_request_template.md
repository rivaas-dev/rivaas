<!--
Title: one short sentence for the whole contribution.
A title that covers more than one module does not start with one module name and a colon.
Do not use an em dash. Use a period, a comma, a colon, or parentheses.
-->

# Summary

<!--
What changed, and why, in a few sentences.
Name the behavior a caller can observe.
Do not repeat the title, and do not use an em dash.
-->

## Related Issue

Refs #

<!--
Use Closes #<number> only when this pull request finishes that issue.
Otherwise keep Refs.
Maintenance with no issue: replace the Refs line with "No related issue (maintenance)."
An empty "Refs #" is not enough.
-->

## Modules

**Modules:**

<!--
List every module this pull request changes, separated by commas.
Use contrib for repository-wide files such as scripts, workflows, and docs.
Example and benchmark directories belong to the parent module.
Do not describe the breaking changes in this section.
-->

## Breaking Changes

<!--
List every breaking public API or behavioral change as its own bullet.

For more than one module, group the bullets under a third-level heading
that names the module in inline code. Each change is its own bullet, for
example: `ExportedName` changed, and who it affects.

Use inline code for functions, methods, types, fields, options, and config values.
Describe source changes and observable behavior. An internal rewrite is not
breaking unless a caller can notice it.

Work through one module at a time. Finish that module's bullets and its
migration before you start the next module.

When a caller must do something, add one GitHub TIP alert immediately after
that module's bullets. Keep the alert outside the list:

> [!TIP]
> **Migration**
>
> Describe the required migration.

The alert contains only steps for the module in the heading above it.
Do not combine steps from different modules. Do not put contribution-wide
steps under the last module. If one migration touches more than one module,
write each module's own responsibility in that module's alert.
Use at most one Migration alert for a module. Omit the alert when that
module needs no caller action. Do not invent a step.

One instruction is a short paragraph. Several instructions are bullets inside
the same alert. Name the API or behavior in each instruction.
Use one Migration heading. Do not nest the alert under a bullet.
Do not add an alert that has no guidance.
Do not use MkDocs admonitions such as "!!! tip".
Do not use an em dash.

Example of two modules. Each alert stays with its own module. This example
is guidance and must not be copied into the pull request:

### `alpha`

- `DoWork` now requires a context.

> [!TIP]
> **Migration**
>
> - Pass a context to `DoWork`.

### `beta`

- The default timeout is now 5 seconds.

> [!TIP]
> **Migration**
>
> - Set the timeout explicitly when the old default was required.

If nothing breaks, write exactly:

None.

None. has to be the only text in this section. Do not add a bullet,
a module heading, or a migration alert beside it.
Write None. only after the diff shows that callers stay compatible.
If the diff does not settle that, say what is still uncertain in a bullet.
Do not turn that uncertainty into None.

When this pull request changes more than one module, put every bullet
under that module's heading. A module with no break needs no heading.
Use at most one migration alert, after that module's bullets.
Do not add another breaking-change bullet after that alert.
-->

## Dependencies

**Depends on:** None

<!--
None is correct when this pull request does not wait on another pull request.
Name the other pull request when it does.
A module release tag is a later step and is not a dependency here.
-->

## Testing

<!--
Say what was run and what the result was.
If nothing was run, write "Tests were not run."
Do not report a pass, coverage, or a CI result that was not observed.
-->

## Checklist

<!--
Check an item only when it is true.
Leave "Relevant tests pass" unchecked when tests were not run.
The other items can be checked when the body and the commits show the evidence.
-->

- [ ] Relevant tests pass.
- [ ] Changes follow module boundaries and contribution guidelines.
- [ ] Public API or behavior changes are documented.
- [ ] Breaking changes are described, if any.
