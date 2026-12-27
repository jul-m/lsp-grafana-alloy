# Coloration references

## Block header with tag (Component)

- Scopes by parts:
  - 1st token: `entity.name.type.grafana-alloy`
  - 2nd token with `"`: `entity.name.tag.grafana-alloy`
  - 3st token starting with `//`: `comment.line.grafana-alloy`
- Example: `loki.source.file "application_logs" {`

## Block header without tag (Block)

- Scopes by parts:
  - 1st token: `entity.name.operator.grafana-alloy`
  - 2nd token starting with `//`: `comment.line.grafana-alloy`
- Example: `stage.match {`


## Variables / (Argument)

- Pattern: `\\b[a-zA-Z_][a-zA-Z0-9_]*\\b`
- Scope: `variable.alloy`