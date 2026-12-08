package docs

import (
	"net/http"

	"obraflow-back/internal/httpx"
)

const swaggerUIHTML = `<!DOCTYPE html>
<html lang="es">
<head>
  <meta charset="UTF-8" />
  <title>ObraFlow API Docs</title>
  <link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css" />
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
  <script>
    window.ui = SwaggerUIBundle({
      url: '/api/v1/docs-json',
      dom_id: '#swagger-ui',
      persistAuthorization: true,
    });
  </script>
</body>
</html>`

type m = map[string]any

func errEx(status int, code, message string, extra ...m) m {
	out := m{"statusCode": status, "error": code, "message": message}
	for _, e := range extra {
		for k, v := range e {
			out[k] = v
		}
	}
	return out
}

var (
	exValidation = errEx(400, "VALIDATION_ERROR", "Datos inválidos", m{
		"details": []m{{"path": "field", "message": "Dato inválido"}},
	})
	exTokenInvalid = errEx(401, "TOKEN_INVALID", "Falta el access token")
	exForbidden    = errEx(403, "FORBIDDEN", "No tienes los permisos necesarios")
	exSuspended    = errEx(403, "TENANT_SUSPENDED", "El tenant está suspendido")
	exRateLimited  = errEx(429, "RATE_LIMITED", "Too Many Requests")
)

func strProp(desc string, example any, extra ...m) m {
	p := m{"type": "string", "description": desc}
	if example != nil {
		p["example"] = example
	}
	for _, e := range extra {
		for k, v := range e {
			p[k] = v
		}
	}
	return p
}

func intProp(desc string, example int, extra ...m) m {
	p := m{"type": "integer", "description": desc, "example": example}
	for _, e := range extra {
		for k, v := range e {
			p[k] = v
		}
	}
	return p
}

func boolProp(desc string, example bool) m {
	return m{"type": "boolean", "description": desc, "example": example}
}

func arrProp(desc string, items m, example any, extra ...m) m {
	p := m{"type": "array", "description": desc, "items": items}
	if example != nil {
		p["example"] = example
	}
	for _, e := range extra {
		for k, v := range e {
			p[k] = v
		}
	}
	return p
}

func objSchema(props m, required []string, example any) m {
	s := m{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	if example != nil {
		s["example"] = example
	}
	return s
}

func pathUUID(name, desc, example string) m {
	return m{
		"name":        name,
		"in":          "path",
		"required":    true,
		"description": desc,
		"schema":      m{"type": "string", "format": "uuid", "example": example},
	}
}

func queryParam(name, desc string, schema m) m {
	return m{
		"name":        name,
		"in":          "query",
		"required":    false,
		"description": desc,
		"schema":      schema,
	}
}

func pageQueryParams() []m {
	return []m{
		queryParam("page", "Número de página a consultar", m{"type": "integer", "minimum": 1, "default": 1, "example": 1}),
		queryParam("limit", "Cantidad de elementos por página (máximo 100)", m{"type": "integer", "minimum": 1, "maximum": 100, "default": 20, "example": 20}),
	}
}

func jsonBody(schema m, required bool) m {
	return m{
		"required": required,
		"content": m{
			"application/json": m{"schema": schema},
		},
	}
}

func resp(desc string, example any) m {
	r := m{"description": desc}
	if example != nil {
		r["content"] = m{"application/json": m{"example": example}}
	}
	return r
}

func respExamples(desc string, namedExamples m) m {
	examples := make(m, len(namedExamples))
	for k, v := range namedExamples {
		examples[k] = v
	}
	return m{
		"description": desc,
		"content":     m{"application/json": m{"examples": examples}},
	}
}

func respNamed(summary string, value any) m {
	return m{"summary": summary, "value": value}
}

func opSpec(tag, summary, desc string, secured bool, params []m, body m, responses m) m {
	entry := m{
		"tags":        []string{tag},
		"summary":     summary,
		"description": desc,
		"responses":   responses,
	}
	if secured {
		entry["security"] = []m{{"bearer": []string{}}}
	}
	if len(params) > 0 {
		entry["parameters"] = params
	}
	if body != nil {
		entry["requestBody"] = body
	}
	return entry
}

func mergePaths(groups ...m) m {
	all := make(m)
	for _, g := range groups {
		for k, v := range g {
			all[k] = v
		}
	}
	return all
}

func buildOpenAPISpec() m {
	return m{
		"openapi": "3.0.3",
		"info": m{
			"title":       "ObraFlow API",
			"version":     "1.0",
			"description": "API multi-tenant de gestión de obras. Los errores siempre tienen la forma `{ statusCode, error, message, details? }`, con `error` como código estable (`VALIDATION_ERROR`, `CONFLICT`, `RATE_LIMITED`…).",
		},
		"servers": []m{{"url": "/api/v1"}},
		"components": m{
			"securitySchemes": m{
				"bearer": m{
					"type":         "http",
					"scheme":       "bearer",
					"bearerFormat": "JWT",
					"description":  "Introduce tu access token JWT",
				},
			},
		},
		"paths": mergePaths(
			authPaths(),
			tenantRoleMemberPaths(),
			platformBranchPaths(),
			crmProjectPaths(),
		),
	}
}

var cachedSpec = buildOpenAPISpec()

// ServeSpec writes the OpenAPI 3.0 JSON document.
func ServeSpec(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, cachedSpec)
}

// ServeUI renders Swagger UI pointing to /api/v1/docs-json.
func ServeUI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(swaggerUIHTML))
}
