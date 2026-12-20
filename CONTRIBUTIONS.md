# Contributions to Mobiki

Mobiki is developed by its maintainer with the help of AI agents and subagents.
We welcome **issue reports and task requests**, but we **do not accept external
code contributions or pull requests**.

## How to request a task

Task requests are handled through GitHub Issues. You do not need to write code
or open a pull request.

1. Open the [GitHub issue form](https://github.com/worotyns/mobiki/issues/new/choose)
   and choose the template that fits your request. You can also browse
   [existing issues](https://github.com/worotyns/mobiki/issues) to see how
   requests are discussed and tracked.
2. Pick the right template:
   - **Task / feature request** for new behavior or improvements,
   - **Bug report** for something that is broken,
   - **Content / docs** for wiki content, documentation, or translation requests.
3. Describe the goal and context, the expected behavior or acceptance criteria,
   and any examples or screenshots that help explain the request. Clear, focused
   requests are easier to triage and verify.
4. Do not paste secrets, tokens, passwords, cookies, private keys, personal
   data, or other sensitive information. Issue content is public.

## What happens next

1. The maintainer triages the issue and decides whether it is in scope and what
   priority it gets.
2. The maintainer implements accepted tasks with AI agents and subagents.
3. Changes are tested, reviewed by the maintainer, and committed to the
   repository.
4. The issue is updated with progress, questions, decisions, and the outcome.
5. Released changes ship as a tagged release and container image published to
   GHCR.

You can follow the workflow in the
[GitHub issue tracker](https://github.com/worotyns/mobiki/issues).

Submitting an issue does not guarantee that it will be implemented: the
maintainer decides the scope and priorities.

## Pull requests: no

- Pull requests are not reviewed and will be closed without being merged.
- There is no invitation to co-develop code or join the project as an external
  code contributor.
- The maintainer decides the scope, design, and priorities of the project.
- We do not provide private support contacts; keep requests in public GitHub
  Issues.
- The maintainer implements accepted tasks, tests them, commits them, and
  releases them (tagged releases and GHCR images).

## Wiki content vs software

Editing wiki pages is separate from contributing to Mobiki software. On a
Mobiki instance, signed-in authors can create and edit wiki pages with a
passkey (`/login`, `/create`). Editing wiki content is not a code contribution;
software features and fixes are requested only through GitHub Issues.

## Project and license

The source code is available in the
[worotyns/mobiki repository](https://github.com/worotyns/mobiki) under the
[MIT License](https://github.com/worotyns/mobiki/blob/main/LICENSE).
