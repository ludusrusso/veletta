# Commit messages

Use Conventional Commits for every commit. Write a short imperative subject
in the form `type(scope): description`. The scope is optional. For example,
`fix(dashboard): show RedCarbon routes`.

Enable the commitlint hook in each checkout with
`git config core.hooksPath .githooks`. It uses npm to run the pinned
commitlint CLI and Conventional Commits preset.
