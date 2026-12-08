# AGENTS.md

Guía de arquitectura, mejores prácticas de **Go** y reglas del proyecto para **ObraFlow Backend (Go)**.

---

## 1. Stack y Estructura

- **Versión de Go**: `1.24+` (entorno actual `go1.27`).
- **Router HTTP**: `github.com/go-chi/chi/v5` bajo prefijo global `/api/v1`.
- **Base de datos**: PostgreSQL con `github.com/jackc/pgx/v5/pgxpool` y SQL directo; migraciones embebidas en `migrations/` (`go:embed`) ejecutadas vía `go run ./cmd/migrate`.
- **Autenticación y Seguridad**: JWT HS256 (`github.com/golang-jwt/jwt/v5`), Argon2id (`golang.org/x/crypto/argon2`) y tokens opacos con SHA-256.
- **Logs y Plantillas**: `log/slog` (JSON estructurado) y `html/template` + `embed` de la librería estándar.
- **OpenAPI / Swagger**: `/api/v1/docs` (Swagger UI) y `/api/v1/docs-json` en `internal/docs/openapi.go`.
- **Especificaciones (HUs)**: Contratos funcionales y escenarios Gherkin en `.specs/` ([.specs/README.md](.specs/README.md)) y decisiones transversales en [.specs/00-arquitectura.spec.md](.specs/00-arquitectura.spec.md).

```text
cmd/
  api/                    # Arranque HTTP, carga de config, graceful shutdown
  migrate/                # Runner idempotente de migraciones SQL (schema_migrations)
  create-platform-admin/  # CLI para crear/promover superadmin de plataforma
internal/
  app/                    # Cableado de dependencias y router /api/v1
  auth/                   # Registro, verificación, login, refresh, logout, perfil, permisos
  branches/               # Sucursales del tenant
  config/                 # Carga y validación estricta de .env / variables de entorno
  crm/                    # Clientes, contactos, tratos (kanban), cotizaciones, actividades
  crypto/                 # Argon2id, tokens SHA-256 y JWT HS256
  db/                     # Pool pgxpool y ejecutor de migraciones
  docs/                   # Especificación OpenAPI 3.0 y Swagger UI
  httpx/                  # Helpers JSON, ApiError, Optional[T], validadores y paginación
  invitations/            # Invitaciones y aceptación (cuenta nueva / existente)
  mail/                   # Mailer file/smtp y plantillas HTML embebidas
  members/                # Miembros del tenant
  middleware/             # Guards JWT, RBAC en tiempo real y platform admin
  platform/               # Administración de tenants de plataforma (superadmin)
  projects/               # Conversión de trato ganado a obra y presupuesto base
  ratelimit/              # Rate limiting en memoria (IP, email, tenant)
  roles/                  # Catálogo de permisos y roles personalizados
  tenants/                # Consulta y edición del tenant activo
```

---

## 2. Lo Mejor de Go — Reglas de Ingeniería

### Diseño de paquetes e interfaces
- **Acepta interfaces, devuelve structs concretos**: define interfaces pequeñas en el paquete consumidor (`Repository`, `SecurityStore`, `Mailer`) en lugar de interfaces gigantes compartidas.
- **Cero dependencias circulares ni paquetes `utils` genéricos**: cada dominio (`auth`, `roles`, `branches`, `crm`, `projects`, etc.) encapsula su modelo, repositorio, servicio y handler HTTP.
- **Simplicidad y shallow nesting (Effective Go + Ponytail)**:
  - Usa *early returns*; evita `else` después de un `return`.
  - Mantén funciones cortas y enfocadas; extrae helpers solo cuando eliminen duplicación real o mejoren la claridad.
  - Prefiere la biblioteca estándar (`net/http`, `html/template`, `log/slog`, `crypto/subtle`, `embed`) antes de añadir dependencias de terceros.

### `context.Context` y ciclo de vida
- Pasa `ctx context.Context` como **primer parámetro** en todo método de servicio, repositorio o IO.
- **Nunca** almacenes `context.Context` dentro de un `struct`.
- En handlers HTTP usa `r.Context()`. En arranque/cierre usa `signal.NotifyContext` y `srv.Shutdown(shutdownCtx)`.

### Manejo de errores
- Verifica y maneja **todos** los errores; no los silencies con `_` (salvo `defer func() { _ = tx.Rollback(ctx) }()` después de `Begin`).
- Envuelve errores de infraestructura con contexto usando `fmt.Errorf("descripción: %w", err)` y compáralos siempre con `errors.Is` o `errors.As`.
- Los errores de negocio hacia el cliente deben ser `*httpx.ApiError` para que `httpx.WriteError` emita el contrato uniforme:
  ```json
  { "statusCode": 400, "error": "VALIDATION_ERROR", "message": "...", "details": [...] }
  ```
- Nunca filtres mensajes internos de SQL, stack traces o errores de driver en respuestas `500 INTERNAL_ERROR`.

### Contratos JSON, Tipos y Fechas
- **Slices nunca `null`**: inicializa todo slice devuelto en JSON con `make([]T, 0)` para garantizar `[]` en respuestas vacías.
- **PATCH parcial con `null` explícito**: usa `httpx.Optional[T]` para distinguir un campo omitido (`Set == false`, no tocar columna) de un `null` explícito (`Set == true && Value == nil`, limpiar a `NULL`).
- **Fechas en UTC**: normaliza todo `time.Time` devuelto por PostgreSQL con `httpx.UTC(...)` / `httpx.UTCPtr(...)` para serializar siempre en ISO 8601 UTC.
- **Cálculos monetarios en enteros**: trabaja montos en centavos y cantidades en base x100 como `int64`, evitando aritmética de punto flotante para dinero.
- **Rutas en `chi/v5`**: registra rutas raíz de colecciones directamente (p. ej. `r.Get("/branches", ...)` junto con `chimiddleware.StripSlashes`), evitando `r.Route("/branches", func { r.Get("/", ...) })` que rompe peticiones sin barra final.

---

## 3. PostgreSQL y `pgx/v5`

- **Consultas parametrizadas siempre**: usa `$1, $2, ...`; jamás concatenes input de usuario en SQL. Escapa comodines de `ILIKE` con `httpx.EscapeLike`.
- **Limpieza de cursores**: tras `pool.Query` o `tx.Query`, usa `defer rows.Close()` (o cierre explícito antes de seguir usando la misma `tx`) y comprueba `rows.Err()`.
- **Errores tipados de Postgres**:
  - Usa `errors.Is(err, pgx.ErrNoRows)` para distinguir ausencia de fila de un fallo de BD.
  - Usa `httpx.IsUniqueViolation(err)` (código SQLSTATE `23505`) para mapear conflictos (`CONFLICT`, `BRANCH_CODE_ALREADY_EXISTS`, `TAX_ID_ALREADY_EXISTS`, `QUOTE_CODE_ALREADY_EXISTS`, `PROJECT_CODE_ALREADY_EXISTS`, `INVITATION_PENDING`).
- **Transacciones atómicas y concurrencia**:
  - Cualquier operación con múltiples escrituras o lectura-verificación-escritura (registro, rotación de refresh token, aceptar invitación, aprobar cotización, convertir trato a obra, `set-default` de sucursal, cambio de rol) debe ir en `tx, err := pool.Begin(ctx)` con `defer func() { _ = tx.Rollback(ctx) }()`.
  - Usa `FOR UPDATE` al consumir tokens de un solo uso, rotar refresh tokens o verificar límites por usuario (ej. cooldown de reenvío).
- **Aislamiento multi-tenant estricto**: toda tabla de negocio debe filtrar por `tenant_id = authCtx.TenantID`. Un recurso perteneciente a otro tenant debe responder `404 NOT_FOUND`, nunca `403`.

---

## 4. Seguridad, Autenticación y RBAC

- **Fail-Closed por defecto**: toda ruta nueva en `internal/app/router.go` debe protegerse explícitamente con `sec.RequirePermissions(...)`, `sec.RequireAnyPermissions(...)` o `sec.RequirePlatformAdmin()`. Solo los endpoints públicos explícitos (`/`, `/docs*`, `/auth/*` públicos, `/invitations/accept`) omiten el middleware.
- **Permisos en tiempo real**: no se cachean permisos en el JWT; `internal/middleware/auth.go` consulta por petición `memberships → tenants → users → role_permissions` y valida `NOT_A_MEMBER`, `EMAIL_NOT_VERIFIED` y `TENANT_SUSPENDED`.
- **Higiene de secretos y logs**:
  - Nunca escribas en `slog` contraseñas, `JWT_SECRET`, `accessToken`, `refreshToken` ni tokens de correo en claro.
  - Usa comparación en tiempo constante (`crypto/subtle.ConstantTimeCompare`) para hashes y `html/template` (auto-escape) para plantillas de correo.
  - Limita el tamaño de payloads JSON entrantes (`io.LimitReader` en `httpx.DecodeJSON`).

---

## 5. Concurrencia y Rendimiento

- Protege cualquier estado compartido en memoria (como `internal/ratelimit/limiter.go`) con `sync.Mutex` / `sync.RWMutex` y **nunca** mantengas un lock adquirido mientras realizas I/O de red o base de datos.
- Reutiliza una única instancia de `*pgxpool.Pool` por proceso.
- Configura timeouts de servidor HTTP (`ReadHeaderTimeout`) y verifica ausencia de data races con `go test -race ./...` cuando toques código concurrente.

---

## 6. Pruebas y Verificación

- **Pruebas unitarias (`*_test.go`)** junto a cada paquete:
  - Usa **table-driven tests** con `t.Run(...)` y helpers marcados con `t.Helper()`.
  - Mockea únicamente las interfaces pequeñas del repositorio/mailer/store para probar reglas de negocio, códigos HTTP y errores `ApiError`.
  - Usa `net/http/httptest` para probar middlewares, rate limiting, parseo/validación HTTP y rutas del router.
- **Pruebas contra PostgreSQL real**: al añadir o modificar queries SQL o migraciones, valida también contra una BD real aplicando `go run ./cmd/migrate`.
- **Checklist obligatorio antes de terminar cualquier cambio**:
  1. Formato estándar: `gofmt -s -w .`
  2. Análisis estático: `go vet ./...`
  3. Compilación completa: `go build ./...`
  4. Tests sin caché: `go test -count=1 ./...` (y `go test -race ./...` si aplica concurrencia)
  5. Si se añadieron o cambiaron endpoints, actualizar `internal/docs/openapi.go` y verificar cumplimiento de los escenarios Gherkin en `.specs/`.

---

## 7. Flujo de Trabajo y Skill `ponytail`

Para **cualquier tarea de código** (implementación, bugfix, refactor, revisión o elección de dependencias), **usa la skill `ponytail` (nivel `full` por defecto)**:

- **El cambio completo más pequeño**:
  1. Reutiliza helpers, repositorios o patrones que ya existen en el proyecto antes de crear algo nuevo.
  2. Usa la librería estándar de Go (`net/http`, `html/template`, `log/slog`, `crypto/subtle`, `embed`, `errors`) antes que dependencias nuevas.
  3. Cero abstracciones, wrappers, opciones o código "por si acaso" (*YAGNI*) que nadie pidió.
  4. Termina todo lo que el cambio toca (llamadores, tests, OpenAPI en `internal/docs/openapi.go`), sin cortar validación en bordes de confianza, manejo de errores críticos ni seguridad.
  5. Toda lógica no trivial nueva (ramas, parsers, dinero, seguridad) lleva al menos un test focalizado.
  6. Si aplicas un atajo con límite conocido, documéntalo con `// shortcut: <límite>, <cuándo mejorarlo>`.
  7. Cierra la respuesta final en 1–2 líneas indicando qué no se probó o qué riesgo debe conocer el usuario.

### Subagentes para Historias de Usuario (`.specs/`)

- **`backend-developer`**: implementa endpoints en `chi`, servicios, repositorios `pgx/v5`, validaciones `httpx` y rutas en `internal/docs/openapi.go` aplicando `ponytail`.
- **`hu-verifier`**: audita cada escenario Gherkin de `.specs/**/*.spec.md`, verifica códigos HTTP (`200`, `201`, `202`, `204`, `400`, `401`, `403`, `404`, `409`, `423`, `429`) y ejecuta `go test -count=1 ./...` y `go vet ./...`.

---

## 8. Comandos del Proyecto

```powershell
# Formatear, analizar y compilar
gofmt -s -w .
go vet ./...
go build ./...

# Ejecutar pruebas
go test -count=1 ./...
go test -race ./...

# Migraciones y CLI
go run ./cmd/migrate
go run ./cmd/create-platform-admin

# Iniciar servidor API (puerto 3000 por defecto)
go run ./cmd/api
```
