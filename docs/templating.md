# Templating

nxgans uses Go [text/template](https://pkg.go.dev/text/template) syntax in two places:

| Where | What is rendered |
|-------|------------------|
| [`templates`](state/templates.md) | the content of a file (`src`) |
| the state file itself | any string value containing `{{` ([per-host values](#per-host-values-in-the-state)) |

Everything is rendered **on your machine**, for every selected host, **before connecting to any host**. A
missing variable or secret stops the whole run with nothing touched.

## What a template sees

| Expression | Value |
|------------|-------|
| `{{ .Vars.x }}` | `vars` of that `templates` entry (file templates only) |
| `{{ .Host.Name }}` | inventory host name |
| `{{ .Host.Address }}` | inventory address |
| `{{ .Host.Groups }}` | list of the host's groups |
| `{{ .Host.OS }}` | `linux` or `windows` |
| `{{ .Host.ContainerRuntime }}` | `docker`, `podman` or `nerdctl` |
| `{{ .Host.Vars.x }}` | inventory variables (defaults → groups → host) |
| `{{ secret "a.b" }}` | a value from the `--secrets` files ([Secrets](secrets.md)) |
| `{{ has .Host.Groups "web" }}` | `true` when the host is in group `web` |

Missing keys are errors (`map has no entry for key "x"`), never silently empty. Exception: `index .Vars "x"`
returns empty for a missing key.

## Syntax cheat sheet

```
{{ .Host.Vars.server_name }}                         value
{{ if eq .Vars.force_https "true" }}...{{ end }}     condition
{{ if has .Host.Groups "web" }}...{{ else }}...{{ end }}
{{ range .Host.Groups }}group={{ . }}
{{ end }}                                            loop
{{- ... -}}                                          trim the whitespace before / after
{{ printf "%s.db.password" .Host.Name }}             build a string
{{ secret (printf "%s.db.password" .Host.Name) }}    a per-host secret
{{/* a comment */}}
```

Built-in functions from Go templates are available: `eq`, `ne`, `lt`, `le`, `gt`, `ge`, `and`, `or`, `not`,
`len`, `index`, `print`, `printf`, `println`, `html`, `js`, `urlquery`.

## Example: a web config

```yaml
# inventory.yaml
defaults: {vars: {env: prod}}
groups:
  web: {vars: {force_https: "true"}}
hosts:
  - {name: web1, address: 10.0.0.5, groups: [web], vars: {server_name: web1.example.com}}
```

```yaml
# state.yaml
templates:
  - path: /etc/apache2/sites-available/app.conf
    src: templates/app.conf.tmpl
    mode: "0644"
    vars: {docroot: /var/www/app}
```

```
# templates/app.conf.tmpl
<VirtualHost *:80>
  ServerName {{ .Host.Vars.server_name }}
  DocumentRoot {{ .Vars.docroot }}
  SetEnv APP_ENV {{ .Host.Vars.env }}
{{- if eq .Host.Vars.force_https "true" }}
  RewriteEngine On
  RewriteRule ^ https://%{HTTP_HOST}%{REQUEST_URI} [L,R=301]
{{- end }}
</VirtualHost>
```

More examples: [`examples/templates/`](../examples/templates/) and
[`examples/demo-server/templates/`](../examples/demo-server/templates/).

## Per-host values in the state

One state can serve several hosts that run the same service with different values. Any string value in
the state that contains `{{` is rendered per host, with the same syntax (`.Host.*`, but no `.Vars`), and
every host gets its own resources in the same run.

```yaml
# state.yaml: defined once
containers:
  - name: api
    image: "ghcr.io/org/api:{{ .Host.Vars.api_tag }}"
    ports: ["{{ .Host.Vars.port }}:8080"]
    env:
      APP_ENV: "{{ .Host.Vars.env }}"
      DB_PASSWORD: '{{ secret (printf "%s.db.password" .Host.Name) }}'
```

```yaml
# inventory.yaml: plain values next to each host
defaults: {vars: {env: prod}}
hosts:
  - {name: web1, address: 10.0.0.5, vars: {api_tag: "1.4.0", port: "8080"}}
  - {name: web2, address: 10.0.0.6, vars: {api_tag: "1.4.0", port: "9090"}}
  - {name: web3, address: 10.0.0.7, vars: {api_tag: "1.5.0", port: "8080"}}
```

```yaml
# secrets (nxgans secrets edit prod.secrets.yaml.age): one key per host
web1: {db: {password: "aaa"}}
web2: {db: {password: "bbb"}}
web3: {db: {password: "ccc"}}
```

| What | Where it lives |
|------|----------------|
| the service | `state.yaml`, once |
| plain values that differ | each host's `vars` |
| plain values shared by all | `defaults.vars` or a group's `vars` |
| secrets that differ | the secrets file, one key per host |

Rules:

- `{{ secret }}` is **only allowed in `env` values** of `containers` and `compose`, which reach the host as a
  `0600` file. Anywhere else it fails with `secrets are only allowed in env values`, because other values can
  show up in commands, `plan -v` output or resource names. For secrets in files, use a `templates` entry.
  Two more places take them, because their content is never shown: `set` of `env_files`, and the whole value
  of a `SetEnv` line in a block's `content` ([details](state/edits.md#secrets-in-setenv-lines)).
- Map **keys** (such as `env` names) are not rendered.
- Duplicates are checked after rendering: two entries that render to the same name on one host are rejected.
- A literal `{{` must be escaped: `'{{"{{"}}.Name}}'` becomes `{{.Name}}` (for example in a
  `docker --format` argument).
- A missing value fails before any host is contacted, naming the host and the field:
  `host web1: state.yaml: template containers[0].image: ... "api_tag"`.
- Whoever runs `apply` needs every secret of the selected hosts. To keep people away from secrets of hosts
  they do not manage, split them into age files with different recipients.

Step by step with checks: [setup guide, step 8.4](setup-guide.md#84-the-same-service-on-several-servers-with-different-values).
