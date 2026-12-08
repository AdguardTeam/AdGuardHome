<!--
This comment is used to simplify checking local copies of the file. Bump this
number every time a significant change is made to this file.

AdGuard-Project-Version: 1
-->

# Security Policy

## Project scale

AdGuard Home is a project intended for small, closed networks. It is meant to run inside your own home or private network. It is not a public cloud-scale DNS service. Running it in a public network carries risks.

We assume the operator controls the network and the host. The attacker we design against is an unprivileged device on that same network: something that can send DNS queries, DHCP requests, or unauthenticated requests to the API. Administrator accounts and the host itself are trusted.

We assume the operator is responsible for the URLs, filtering rules, and file paths that they add to AdGuard Home. We generally consider those to be trusted.

How closely a report matches this picture determines how quickly we act on it. See [How we triage reports](#how-we-triage-reports).

## Reporting vulnerabilities

Please report vulnerabilities through [GitHub Security Advisories][advisories].

> [!IMPORTANT]
> Please don’t open public issues for security vulnerabilities.

Please attach a minimal reproduction: a `dig` command, an HTTP request, or a short Shell script. Tell us what the attacker controls and what they need.

### Email

You can also send a copy of your report by email to <security@adguard.com>. To make sure that your report reaches us, please:

1. Include the words “AdGuard Home” and “vulnerability” to the subject line as well as a short description of the vulnerability. For example:

   > AdGuard Home API vulnerability: possible XSS attack

1. Make sure that the message body contains a clear description of the vulnerability.

1. Be informative, but concise. Three to-the-point sentences written by a human are better than thirty sentences written by a machine, however elaborate.

If you have not received a reply to your email within 7 days, please follow up with us at <security@adguard.com>. Once again, make sure that the word “vulnerability” is in the subject line.

[advisories]: https://github.com/AdguardTeam/AdGuardHome/security/advisories/new

## How we triage reports

We read every report, and we reply to every report that describes a concrete, reproducible problem. What happens after that depends on the attacker the report assumes. Reports that match this picture should get prompt triage, a fix on the regular release schedule, and credit in the advisory.

If a similar report has already been submitted, we will inform you about that.

A report that needs the installation to be reachable from the public internet, (for example, listening on a public-facing TCP socket) or assumes the attacker already has administrator credentials or control of the host, may not result in an advisory. If you are unsure where your report falls, Email us at <security@adguard.com> and describe the issue.
