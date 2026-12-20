# Contributing to Mobiki

Mobiki is developed by its maintainer with the help of AI agents and subagents. We welcome **issue reports and task requests**, but we **do not accept external code contributions or pull requests**.

## Issues: yes

- Request a task or feature with the **Task or feature request** form.
- Report a problem with the **Bug report** form.
- Request wiki content, documentation, or translations with the **Content, docs, or translation** form.

Describe the goal, context, expected behavior, and acceptance criteria. Never include secrets, tokens, passwords, personal data, or private logs. Issue content is public.

Submitting an issue does not guarantee that it will be implemented: the maintainer decides the scope and priorities.

## Pull requests: no

- Pull requests are not reviewed and will be closed without being merged.
- There is no invitation to co-develop code or join the project as an external code contributor.
- The maintainer implements accepted tasks, tests them, commits them, and releases them (tagged releases and GHCR images).

The source code is available in the [worotyns/mobiki repository](https://github.com/worotyns/mobiki) under the MIT License.

## How the workflow works

1. The maintainer triages the issue and decides whether it is in scope.
2. Accepted tasks are implemented with AI agents and subagents.
3. Changes are tested, reviewed by the maintainer, and committed.
4. The issue is updated with progress, decisions, and the outcome.
5. Released changes ship as a tagged release and container image.

## Contributions page

A running Mobiki instance serves the same guide at `/contributions`. The page is part of the web UI and is translated together with the rest of the wiki (see the [README](README.md) for configuration and localization notes). See also the [worotyns/mobiki repository](https://github.com/worotyns/mobiki).

## Wiki content vs software

Editing wiki pages is separate from contributing to Mobiki software. On a Mobiki instance, signed-in authors can create and edit wiki pages with a passkey (`/login`, `/create`). That is not a code contribution; software features and fixes are requested only through GitHub Issues.
