<!--
This comment is used to simplify checking local copies of the file. Bump this
number every time a significant change is made to this file.

AdGuard-Project-Version: 1
-->

# Contributing

If you want to contribute to AdGuard Home by filing or commenting on an issue or opening a pull request, please follow the instructions below.

## Scope

AdGuard Home is intended for small closed networks. It is meant to run inside your own home or private network. It is not a public cloud-scale DNS service.

> [!IMPORTANT]
> If you believe you have found a security vulnerability, please don’t open a public issue for it. See [SECURITY.md][security] for how to report it privately.

[security]: SECURITY.md

## General recommendations

- **Avoid posting comments like “+1” or “this”.** Use the :+1: reaction on the issue instead, so we can see the level of support for issues.

- **Avoid filing issues about localization errors** or sending localization updates as PRs. We’re using [CrowdIn] to manage our translations and we generally update them before each Beta and Release build. You can learn more about translating AdGuard products [in our Knowledge Base][kb-trans].

- **Avoid filing issues about a filtering-rule list that misbehaves.** Such problems are tracked through the [separate form for filtering issues][form].

- **Avoid sending or requesting updates to filtering-rule lists,** such as the ones for the Blocked Services feature or the list of approved filtering-rule lists. We update them from the [separate repository][hostlist] once before each Beta and Release build.

- Please **follow the instructions in the issue and PR templates** and provide data for reproducing issues.

- Please **write the title of your issue or pull request in English.** Any language is fine in the body. An English title helps people and bots find duplicates.

[CrowdIn]:  https://crowdin.com/project/adguard-applications/en#/adguard-home
[form]:     https://link.adtidy.org/forward.html?action=report&app=home&from=github
[hostlist]: https://github.com/AdguardTeam/HostlistsRegistry
[kb-trans]: https://kb.adguard.com/en/general/adguard-translations

## Issues

### Step 1. Search first

Please **make sure that the issue is not a duplicate or a question.** If it’s a duplicate, please react to the original issue with a thumbs up. If it’s a question, search our [Wiki] first. If you do not find the answer, post the question on the GitHub [Discussions] page.

[Discussions]: https://github.com/AdguardTeam/AdGuardHome/discussions/categories/q-a
[Wiki]:        https://github.com/AdguardTeam/AdGuardHome/wiki

### Step 2. Use the templates

Developers must reproduce the faulty behavior to fix an issue. Please follow the instructions in the issue template carefully.

> [!NOTE]
> We may close issues that do not include the data needed to reproduce the problem.

### Step 3. Review before submitting

Make sure you’re following the general recommendations above.

## Pull requests

### Step 1. Search first

Search for the problem first. Other contributors may already be working on it, and the maintainers may have rejected a similar change before.

### Step 2. Discuss your change before writing code

Let the maintainers evaluate your proposal before you write code. Because of a recent increase in low-effort and AI-generated (“vibe-coded”) pull requests, we cannot review contributions that were not discussed first.

> [!IMPORTANT]
> We may close pull requests without a detailed review if the change was not discussed in an issue first. This is not a judgment on the contribution itself. We do not have the capacity to review unsolicited large changes line by line. If the same contributor repeats this pattern, we may limit their ability to open issues or pull requests here.

### Step 3. Use the template and the code guidelines

The pull request template asks for a link to the issue where your change was approved (`Closes #NNNN.`) and a short description of how the change works. We also have a set of [code guidelines][hacking] that we expect the code to follow. Please make sure you follow them.

[hacking]: https://github.com/AdguardTeam/CodeGuidelines/blob/master/Go/Go.md

### Step 4. Check code style and tests

Make sure that it passes linters and tests by running the corresponding checks. For backend changes, it’s `make go-check`. For frontend changes, run `npm run check` from the `client_v2` directory. It runs the linter, the type checker, and the unit tests. A bug fix or a new behavior should come with a test that fails without the change.

A manual test is often required. We continue to improve our test suites, but they do not cover everything yet.
