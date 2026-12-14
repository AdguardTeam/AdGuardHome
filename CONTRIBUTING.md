<!--
This comment is used to simplify checking local copies of the file. Bump this
number every time a significant change is made to this file.

AdGuard-Project-Version: 1
-->

# Contributing

This guide covers three ways to contribute: open an issue, comment on an existing issue, or open a pull request.

## <a href="#scope" id="scope" name="scope">Scope</a>

AdGuard Home is intended for small, closed networks, such as your home or private network. It is not a public cloud-scale DNS service. Running it in a public network carries risks.

> [!IMPORTANT]
> If you believe you have found a security vulnerability, please don’t open a public issue for it. See [SECURITY.md][security] for how to report it privately.

[security]: SECURITY.md

## <a href="#general" id="general" name="general">General recommendations</a>

- **React with :+1: on the issue instead of posting “+1” or “this”.** We count reactions to see how much support an issue has.

- **Send translation fixes to [Crowdin], not to issues or pull requests.** We update translations from Crowdin before each beta and release build.

    To learn how it works, see [AdGuard translation program][kb-trans].

- **Report problems with a single blocklist through [the report form][form], not as an issue.** The blocklists are not part of AdGuard Home, so we can’t fix their contents here.

- **Send service blocklist changes to the [Host Lists Registry][hostlist], not as issues or pull requests.** We take the lists from the registry before each beta and release build, including the lists behind the *Blocked services* feature.

- **Follow the templates.** They ask for the data we need to reproduce a problem or implement a feature.

- **Write the title of your issue or pull request in English.** An English title helps people and bots find duplicates. The body can be in any language.

[Crowdin]:  https://crowdin.com/project/adguard-applications/en#/adguard-home
[form]:     https://link.adtidy.org/forward.html?action=report&app=home&from=github
[hostlist]: https://github.com/AdguardTeam/HostlistsRegistry
[kb-trans]: https://kb.adguard.com/en/general/adguard-translations

## <a href="#issues" id="issues" name="issues">Issues</a>

### <a href="#issues-search" id="issues-search" name="issues-search">Step 1. Search first</a>

**Search the existing issues first: your problem may already be reported.** If you find it, react with :+1: to that issue instead of opening a new one.

If you have a question, look through the [Wiki] first. If you do not find the answer there, ask in [Discussions] instead of opening an issue.

[Discussions]: https://github.com/AdguardTeam/AdGuardHome/discussions/categories/q-a
[Wiki]:        https://github.com/AdguardTeam/AdGuardHome/wiki

### <a href="#issues-tmpl" id="issues-tmpl" name="issues-tmpl">Step 2. Use the templates</a>

To fix a problem, we first need to reproduce it. The issue template asks for the data that lets us do that. Do not ignore it.

> [!NOTE]
> We may close issues that do not include the data needed to reproduce the problem.

### <a href="#issues-review" id="issues-review" name="issues-review">Step 3. Review before submitting</a>

Check that the title is in English and the report has all the necessary information the template asks for.

## <a href="#pr" id="pr" name="pr">Pull requests</a>

### <a href="#pr-search" id="pr-search" name="pr-search">Step 1. Search first</a>

Search the existing issues and pull requests first. Other contributors may already be working on the same change, and maintainers may have rejected a similar one before.

### <a href="#pr-issue" id="pr-issue" name="pr-issue">Step 2. Create an issue to discuss your change</a>

Wait for a maintainer to approve the change before you write code. We review only the changes we have agreed on in advance, so you do not spend time on work we cannot use.

Because of a recent increase in low-effort and AI-generated (“vibe-coded”) pull requests, we cannot review contributions that were not discussed first.

> [!IMPORTANT]
> We may close a pull request without a detailed review if we did not agree on the change in an issue first, or if it falls outside the scope above.
>
> If the same person keeps sending changes without discussing them first, we may limit their open pull requests or block them from opening issues and pull requests in our repositories.

### <a href="#pr-tmpl" id="pr-tmpl" name="pr-tmpl">Step 3. Use the template and the code guidelines</a>

The pull request template asks for a link to the issue where your change was approved (`Closes #NNNN.`) and a short description of how the change works. We also have a set of [code guidelines][hacking] that we expect the code to follow. Please make sure you follow them.

[hacking]: https://github.com/AdguardTeam/CodeGuidelines

### <a href="#pr-review" id="pr-review" name="pr-review">Step 4. Check code style and tests</a>

Make sure that it passes linters and tests by running the corresponding checks. For backend changes, it’s `make go-check`. For frontend changes, run `npm run check` from the `client_v2` directory. It runs the linter, the type checker, and the unit tests. A bug fix or a new behavior should come with a test that fails without the change.

A manual test is often required. We continue to improve our test suites, but they do not cover everything yet.
