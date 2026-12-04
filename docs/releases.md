# Releases independientes

DockPulse mantiene un repositorio y dos líneas de releases. `control-vX.Y.Z` publica solamente `ghcr.io/agugliotta/dockpulse-control:X.Y.Z`; `agent-vX.Y.Z` publica solamente `ghcr.io/agugliotta/dockpulse-agent:X.Y.Z`. Cada imagen conserva su propio `latest` y tag de commit. Los tags y releases `v*` existentes se conservan; ya no disparan publicaciones nuevas. La versión embebida del binario es `X.Y.Z`.

## Qué componentes publicar

| Cambio | Release |
| --- | --- |
| `cmd/dockpulse-control`, `internal/control`, `internal/store`, `web`, `Dockerfile.control` | control |
| `cmd/dockpulse-agent`, `internal/agent`, `Dockerfile.agent` | agent |
| Contratos `internal/domain`, autenticación `internal/auth`, `internal/version`, dependencias Go compartidas | revisar ambos y publicar ambos si cambia su comportamiento o build |
| Compose, configuración, CI, documentación | revisar consumidores; documentación sola no requiere imágenes |

Comparar contra el último tag **de cada componente**, no contra la última release global. Incluir la decisión de alcance en el PR. Un cambio compartido exige probar ambos; no obliga a incrementar ambos si se demuestra que uno no cambia. Las pruebas Go, web y de despliegue siguen cubriendo todo el repositorio.

## Compatibilidad comprobable

`internal/domain/compatibility.go` define `AgentProtocol = 1`. Cada agente nuevo lo reporta en heartbeats autenticados (el registro conserva el payload heredado para permitir rollback del servidor); el servidor persiste el valor en SQLite. Un protocolo igual al soportado es compatible, uno menor requiere actualizar el agente y uno mayor requiere actualizar el servidor. Los números de release **no** determinan esta regla. Incrementar el protocolo al cambiar de forma incompatible requests, respuestas, autenticación o semántica de acciones; cambios aditivos compatibles conservan el protocolo. Actualizar pruebas y mensaje de migración en ese mismo PR.

Transición: los agentes sin campo de protocolo (`0`) con versiones exactas `0.3.6`, `0.3.7`, `0.3.8`, `0.3.9`, `0.3.10` y `0.3.11` se asignan explícitamente al contrato 1 auditado (incluye `sensitive_policy`; el contrato `internal/domain/types.go` no cambia entre esos tags). No hay rangos inferidos ni regla de igualdad de versiones. Cualquier otro agente sin protocolo queda **unknown**. Se conserva su comportamiento anterior; preflight advierte que conviene actualizarlo para verificar compatibilidad. Un protocolo declarado incompatible bloquea acciones sobre aplicaciones; self-update sigue disponible para recuperación.

System muestra instalación, última release y compatibilidad por separado. Una release nueva no implica incompatibilidad. La consulta paginada de GitHub filtra drafts, prereleases y tags ajenos, seleccionando el mayor SemVer estable de cada componente. No usa `/releases/latest`. Si falla alguna página, descarta resultados parciales y muestra desconocido (timeout 5 s, cache 5 min, 30 s ante errores). Antes de la primera release independiente, no usa una release conjunta como sustituto. No requiere credenciales GitHub, pero puede verse afectada por rate limits.

## Transición y despliegue

1. Confirmar que no haya jobs `queued`/`running` ni lotes pendientes o ejecutándose. Suspender nuevas operaciones durante la ventana de despliegue y verificar también ejecutores pendientes en agentes.
2. Respaldar consistentemente SQLite (API backup de SQLite o copia con el control detenido), archivos Compose y env, preservando permisos y la clave de cifrado. Registrar imágenes y digests previos.
3. Adoptar el Compose de la release oficial. Usar `DOCKPULSE_CONTROL_VERSION` en `control.env` y `DOCKPULSE_AGENT_VERSION` en `agent.env`; el Compose por rol acepta `DOCKPULSE_VERSION` como fallback heredado. Nunca fijar ambos componentes desde una variable conjunta en una instalación nueva.
4. Actualizar primero el control compatible con agentes heredados, después los agentes que necesiten cambios. En esta transición ambos incorporan cambios: control agrega descubrimiento/compatibilidad y agent reporta protocolo y soporta el pin independiente en self-update.
5. Ejecutar `docker compose --env-file deploy/<rol>.env -f deploy/docker-compose.<rol>.yml pull <servicio>` y `up -d --no-deps <servicio>` exclusivamente para DockPulse (`dockpulse-control` o `agent`). No usar Update all ni actualizar aplicaciones del homelab.
6. Verificar versión embebida, imagen oficial/digest, health, heartbeat, inventario y compatibilidad. Persistir el pin nuevo después de self-update: la ejecución no edita env. Conservar backups y pin anterior para rollback.

`DOCKPULSE_AGENT_UPDATE_VERSION=latest` en el control resuelve únicamente la release del agente. El alias `DOCKPULSE_UPDATE_VERSION` sigue aceptado. Si la consulta falla, no se ofrece un target `latest` sin verificar; el endpoint también rechaza esa resolución. Un pin explícito sigue disponible. El servidor se actualiza con su Compose; no configurar self-update del agente contra el servicio de control.

La migración 005 agrega una columna de protocolo sin eliminar datos. Para rollback, restaurar los Compose/env anteriores y volver a imágenes oficiales previas; el control antiguo ignora esa columna. Restaurar el backup completo solamente si hace falta recuperar datos, preservando la clave de cifrado. Las versiones anteriores vuelven a consultar releases conjuntas y no comprueban protocolos.

## Publicar futuras releases

1. PR con alcance por componente, compatibilidad y pruebas. Esperar CI, merge a `main` y esperar también CI del commit integrado.
2. Elegir el siguiente número **no publicado** del componente, incluyendo imágenes de releases conjuntas existentes. Para esta transición se usa `0.3.12` en ambos porque `0.3.11` ya existe en ambos registros. Que coincidan una vez no los acopla.
3. Crear y enviar únicamente el tag necesario sobre ese commit: `git tag control-vX.Y.Z <sha>` y `git push origin control-vX.Y.Z` (o `agent-vX.Y.Z`). Para cambios de ambos, enviar ambos tags.
4. El workflow valida formato estable, pertenencia a main y CI exitoso del mismo SHA, construye/push solamente ese componente y crea la release oficial después del push. Nunca sobrescribe una imagen versionada existente. No mueve `latest` hacia atrás en una release de mantenimiento. No publica prereleases.
5. Verificar workflow, release e imagen antes de desplegar. Si falla después del push, no sobrescribir la imagen ni mover tags: comprobar digest/revisión y completar la publicación oficial faltante, o corregir mediante un nuevo PR y una nueva versión.

La portada global de GitHub puede seguir mostrando una release conjunta anterior; System y la guía usan tags por componente. Las publicaciones independientes no modifican ese puntero global.
