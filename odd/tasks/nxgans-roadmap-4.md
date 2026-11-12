# nxgans roadmap 4: secrets edit/rekey, host groups

Objective: `nxgans secrets edit|rekey` and inventory host groups. Branches: `feat/secrets-edit-rekey`, `feat/host-groups` (stacked). Delivery: ask-on-risk. Test runner: `go test ./...`.

## Specs

- S1: "nxgans secrets edit y rekey, para editar un archivo cifrado o actualizar quién puede leerlo sin pasos manuales".
  - S1a: `edit` decrypts to a private temp file, opens `$VISUAL`/`$EDITOR` (fallback `vi`), validates, re-encrypts only when changed, always removes the temp file; invalid YAML leaves the encrypted file untouched.
  - S1b: `rekey` re-encrypts one or more files for the current recipients.
  - S1c (assumption): recipients come from `-r`/`-R`, defaulting to `.age-recipients` next to the file; writes are atomic.
- S2: "Grupos de servidores en el inventario".
  - S2a: top-level `groups:` with optional `vars`; hosts list `groups: [...]`; undefined groups are an error.
  - S2b: vars precedence defaults < groups (in host order) < host; templates see `.Host.Groups`.
  - S2c: `--group <name>` runs on the hosts of a group; it cannot be combined with `--host`.
- S3: "espero estes acutalizando el readmap con lo que hemos hehco" → ROADMAP Done section updated with each feature.

## Tasks

- [x] T1 (S1, S3) secrets edit + rekey + docs — inline — commit "feat(cli): add nxgans secrets edit and rekey"
- [x] T2 (S2, S3) host groups + docs — inline — commit "feat(inventory): add host groups"

Route evidence: sequential units, no parallel writers, no context backstop → inline.

## Log

- L1 (2026-11-11, user): "ok vamos por ahora con esto por favor : - nxgans secrets edit y rekey, para editar un archivo cifrado o actualizar quién puede leerlo sin pasos manuales. - Grupos de servidores en el inventario.  , espero estes acutalizando el readmap con lo que hemos hehco apenas temrines de ahcer esto me avisas por favor apra hace runa pruba con mi servidor pues con otro servidor que tengo"
- L2: T1 evidence: RED observed (7 tests, one panicked: guarded); `go test -count=1 ./...` 9 pkgs ok. Tests use a fake $EDITOR script that records temp path/perms: temp 0600 in 0700 dir, removed after edit; unchanged → file bytes identical; invalid YAML or failing editor → original kept; rekey add/remove recipients and multiple files; bad key → untouched. README + ROADMAP Done updated.
- L3: T2 evidence: RED observed (vet: Host.Groups unknown, new tests); `go test -count=1 ./...` 9 pkgs ok. Precedence defaults < groups (host order) < host tested; undefined/invalid/repeated groups rejected; `--group` selects; `--group`+`--host` and unknown group exit 2 without dialing; `.Host.Groups` + `has` in templates. README, example inventory, ROADMAP Done updated.
- L4: Verifier: S1b, S1c, S2a-c, S3 PASS; S1a FAIL — B1 plaintext temp left on disk when killed by SIGHUP/SIGTERM during the editor (only os.Interrupt was trapped). Correction: edit traps SIGHUP/SIGTERM/SIGINT while the editor runs, forwards the signal, removes the temp dir, exits 1; editor runs via `sh -c "exec $EDITOR \"$@\""` so the signal reaches the editor (found: without exec the editor was orphaned). Also: emptied file aborts (A1), quoted editor paths work (A2), rekey stop-on-first-failure documented (A3), lock-out warning (A4), deterministic group-name error (A6). RED observed (test binary killed by SIGHUP; 4 more tests); `go test -count=1 ./...` 9 pkgs ok.
- L5: Verifier recheck: B1 FIXED (HUP/TERM → exit 1, temp dir gone, encrypted file unchanged, no orphan with a single-process editor). Advisory kept: editor scripts without exec can orphan their children (no plaintext held). Found and deleted a plaintext leftover in /tmp from the pre-fix RED run (test fixture "password: x"); tests now set TMPDIR to a per-test dir. Signal message reads "interrupted (SIGHUP: session closed)". 9 pkgs ok.
