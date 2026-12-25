# Security policy

## Report a vulnerability

Report it privately through GitHub:
[open a private report](https://github.com/NexuraGrid/nxgans/security/advisories/new)
(also under **Security → Report a vulnerability** in this repository).

Do not open a public issue or pull request for a vulnerability: nxgans runs as root on servers and handles
secrets.

Include, when you can:

- the version (`nxgans -V`) and the operating system of the host;
- a minimal inventory and state that show the problem, with **no real secrets, addresses or keys**;
- what an attacker needs (for example a normal user on the host) and what they gain.

## Supported versions

Fixes go into a new release. Older releases do not get backports, so update to the latest one
([install](docs/install.md#check-and-update)).

## What to report

The [security model](docs/security.md) lists what nxgans protects. A way around any of those protections is a
vulnerability, for example:

- a secret, password or deploy key shown in the output, in a command line or in a file others can read;
- a user of the host who makes nxgans write or delete something outside their own files;
- a connection accepted with a host key that is not in `known_hosts`;
- a value of the inventory or the state that runs as a shell command where it should not.

The [known gaps](docs/security.md#known-gaps-tracked-in-the-roadmap) are already public, and so are the points
under [your responsibility](docs/security.md#your-responsibility).
