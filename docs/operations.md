# Uso, operación y troubleshooting

Esta guía describe el comportamiento operativo del MVP. El control valida las políticas centrales al despachar; el agente vuelve a inspeccionar el contrato y las guardas locales antes de tocar Docker. Una política cambiada después de la aceptación afecta nuevas solicitudes.

## Rutina recomendada

1. Revisar **Agents**: no ejecutar cambios en agentes `degraded` u `offline`.
2. Ejecutar **Refresh inventory** en el agente objetivo.
3. Filtrar workloads con update y abrir el detalle.
4. Revisar **Update readiness**: el preflight muestra agent, scope, políticas, contrato y digest.
5. Ejecutar dry-run y revisar todos los pasos y warnings. Dry-run es una inspección; no cambia Docker.
6. Confirmar **Update now** cuando el preflight lo permita; el preview es opcional y no garantiza que la ejecución vaya a terminar correctamente.
7. Para una primera intervención, actualizar un servicio no crítico antes que un stack completo.
8. Seguir el job hasta estado terminal y revisar logs del servicio después de DockPulse.

DockPulse confirma que el contenedor quedó `running`; no confirma que la aplicación responda correctamente. La validación funcional posterior sigue siendo responsabilidad del operador.

## Significado de estados

### Agentes

| Estado     | Condición                                   | Acción sugerida                       |
| ---------- | ------------------------------------------- | ------------------------------------- |
| `healthy`  | heartbeat recibido hace 45 segundos o menos | Operación normal                      |
| `degraded` | heartbeat entre 45 y 90 segundos            | Revisar red/carga antes de actualizar |
| `offline`  | sin heartbeat por más de 90 segundos        | No se despachan updates               |

La freshness usa el reloj del control plane, no el timestamp informado por el agente.

### Workloads

| Indicador          | Significado                                                          |
| ------------------ | -------------------------------------------------------------------- |
| `update available` | digest local y remoto conocidos, y diferentes                        |
| `ignored`          | excluido operativamente; no se actualiza                             |
| `protected`        | bloqueo explícito para evitar mutaciones accidentales                |
| `sensitive`        | servicio con datos; requiere autorización desde Management policy o label explícita |
| `manageable=false` | el agente no puede reconstruir/administrar el objetivo con seguridad |

`ignored` y `protected` bloquean updates; se mantienen separados para expresar intención operativa. Un error de registry puede aparecer en `safety_reason` sin volver no administrable al contenedor: significa que la evaluación de update quedó incompleta.

## Preflight y dry-run

La vista de detalle de un workload ejecuta un preflight para el scope seleccionado (`container`, `service` o `stack`). El preflight no toca Docker; resume las condiciones que pueden permitir, advertir o bloquear un update:

- conectividad y modo del Agent;
- scope válido para Docker run o Compose;
- contrato administrable y directorio Compose disponible;
- flags `ignored` y `protected`;
- política de workloads sensibles;
- comparación de digest local/remoto.

`Can dry-run` y `Can update` se calculan por separado. Un Agent en read-only puede permitir dry-run pero bloquear update; un workload no administrable bloquea ambos. El preview es opcional. Un update de stack revisa las políticas de todos sus workloads conocidos y vuelve a validar los servicios del archivo Compose en el Agent. Las actualizaciones de servicio usan `--no-deps` para no recrear dependencias fuera del scope seleccionado.

Dry-run crea una inspección auditable en Activity. Si aparece como `Inspection`, significa que DockPulse validó y guardó el plan, no que haya recreado contenedores.

## Detección de imágenes

El agente consulta `Docker-Content-Digest` del manifest asociado a la referencia actual. El método funciona con Docker Hub y registries v2 anónimos.

- Un tag mutable —incluido `latest`— no se considera seguro por sí mismo.
- `update_available=true` exige digest local y remoto conocidos y distintos.
- Sin `RepoDigest` local, sin header remoto o con error de registry, DockPulse no afirma que exista un update.
- Registries privados con autenticación no forman parte del MVP.
- Una referencia fijada por digest se consulta por ese digest, no por `latest`. DockPulse no busca una versión posterior a un pin inmutable.
- Un cambio de digest puede incluir una reconstrucción del mismo tag; revisar release notes de la imagen fuera de DockPulse.

## Versiones y self-update

El pie de la barra lateral consulta `/api/v1/health` al abrir la aplicación y cada 30 segundos. Muestra la versión del binario de control y el estado de conexión observado; si la consulta falla o tarda más de 5 segundos, indica `Control unreachable`. El enlace abre **System**.

La vista **System** muestra:

- versión actual del control plane, tomada del binario en ejecución;
- versión actual de cada Agent, reportada por heartbeat;
- target de agentes configurado en `DOCKPULSE_AGENT_UPDATE_VERSION` (alias heredado: `DOCKPULSE_UPDATE_VERSION`).
- último release estable de cada componente publicado en GitHub, con enlace a sus notas y fecha de verificación;
- estado por componente: actualización disponible, al día, versión posterior al estable o sin verificar.

La consulta de releases tiene un timeout de 5 segundos y cache de 5 minutos (30 segundos ante errores). Si GitHub no responde, la pantalla conserva las versiones instaladas y muestra el estado como no verificado, sin afirmar que estén al día. Esto consulta releases publicados, no verifica la disponibilidad ni el digest de las imágenes en el registry.

Si `DOCKPULSE_AGENT_UPDATE_VERSION=latest`, el botón de actualización usa el número del último release verificado. Sin esa verificación, el botón queda deshabilitado. Un target fijo se respeta aunque haya un release posterior; no se ofrece reinstalar la misma versión ni bajar de versión. Versiones de desarrollo o prerelease se muestran sin afirmar que estén al día. Docker resuelve el digest durante el pull.

El self-update de Agents es opt-in. Requiere:

- `DOCKPULSE_READ_ONLY=false`;
- `DOCKPULSE_SELF_UPDATE_ENABLED=true`;
- `DOCKPULSE_SELF_UPDATE_DIR`, `DOCKPULSE_SELF_UPDATE_PROJECT` y `DOCKPULSE_SELF_UPDATE_SERVICE` apuntando al Compose que ejecuta ese Agent.
- `DOCKPULSE_SELF_UPDATE_COMPOSE_FILE` y `DOCKPULSE_SELF_UPDATE_ENV_FILE` identificando los archivos usados al instalar. Los defaults son `<dir>/deploy/docker-compose.agent.yml` y `<dir>/deploy/agent.env`.

Desde **System**, el botón **Self-update** crea un job auditable y el Agent ejecuta:

```text
docker compose --project-directory <dir> --env-file <env-file> -f <compose-file> -p <project> pull <service>
docker compose --project-directory <dir> --env-file <env-file> -f <compose-file> -p <project> up -d --no-deps <service>
```

Para actualizar el Server, usar su Compose con `DOCKPULSE_CONTROL_VERSION`. El self-update desde System selecciona exclusivamente releases del Agent y no debe apuntar al servicio de control.

El self-update inyecta `DOCKPULSE_AGENT_VERSION` y el alias heredado `DOCKPULSE_VERSION` durante la ejecución; no reescribe el archivo de entorno. Después de verificar la salud, persistir el nuevo pin en `agent.env` para evitar que un futuro `compose up` manual restaure el pin anterior.

System muestra la compatibilidad por separado de las actualizaciones disponibles. Un protocolo incompatible bloquea dry-run y updates de workloads, pero mantiene self-update para recuperación. Un agente heredado no auditado muestra compatibilidad desconocida; su comportamiento anterior se conserva, con advertencia en preflight. Consultar la [regla y tabla de transición](releases.md).

## Políticas y labels

### Docker run

Opt-in básico:

```bash
--label io.dockpulse.manage=true
```

Para un workload sensible se puede habilitar el permiso desde **Management policy** en el manager. Como alternativa de configuración local:

```bash
--label io.dockpulse.manage=true \
--label io.dockpulse.allow-sensitive=true
```

Guardas adicionales:

```bash
--label io.dockpulse.manage=false     # desactiva siempre
--label io.dockpulse.sensitive=true  # fuerza clasificación sensible
```

Las labels de un contenedor existente no se cambian en caliente de forma fiable; recrearlo con el contrato correcto y ejecutar refresh.

### Ignore y protect

Desde la UI se pueden aplicar por contenedor. En Compose, ignore/protect de stack actualiza todos los contenedores conocidos del mismo `agent_id + compose_project`. Una sincronización posterior conserva esas políticas aunque Docker recree el contenedor con otro ID o falte temporalmente del inventario. Las decisiones que ya se perdieron antes de esta corrección deben revisarse y restablecerse explícitamente; no pueden inferirse de un inventario nuevo. El sufijo `.dockpulse-backup` queda reservado para candidatos de rollback; esos contenedores no se incorporan al inventario ni reciben la identidad del servicio.

### Autorizar servicios con datos desde el manager

En **Inventory → servicio → Management policy**, el control **Updates for this data service** permite habilitar y bloquear updates sin editar Compose ni archivos de los agentes. El permiso se guarda en la base del manager, sobrevive a reinicios y a recreaciones que conservan el nombre del contenedor en el mismo agente. Habilitarlo no inicia una actualización.

Sin una decisión desde la UI se respeta `io.dockpulse.allow-sensitive=true`. Una decisión del manager tiene prioridad: **Blocked** bloquea incluso si existe ese label. `Sensitive` sigue indicando que el servicio maneja datos; el inventario distingue **Updates allowed** y **Updates blocked**. Antes de actualizar, revisar backups y compatibilidad.

El manager envía la política dentro de cada solicitud firmada, limitada al contenedor o a los servicios del proyecto seleccionado. El agente la revalida al ejecutar y al revisar la configuración Compose actual. Un permiso no habilita otros servicios del stack, ni supera read-only, ignore, protect, `io.dockpulse.manage=false` o un contrato no administrable.

Este control requiere actualizar tanto el manager como los agentes y refrescar el inventario. Agentes anteriores no interpretan la política central y pueden seguir rechazando el update. La migración agrega una columna nullable; no cambia decisiones previas. Al volver a una versión anterior, los permisos del manager dejan de aplicarse: esa versión respeta solamente el label local. Revisar esos labels antes del rollback, especialmente si el manager bloqueaba un servicio cuyo label permitía actualizaciones. El esquema adicional no elimina datos y es compatible con las consultas anteriores.

## Qué hace un update

### Contenedor creado con `docker run`

El dry-run inspecciona el contrato y redacta valores de environment. La ejecución:

1. hace pull de la referencia actual;
2. detiene y renombra el contenedor anterior como candidato de rollback;
3. crea el reemplazo con el contrato reconstruido;
4. conecta redes adicionales;
5. arranca y verifica `State.Running=true`;
6. elimina el candidato de rollback.

Si falla después del rename, usa un contexto de recuperación independiente para eliminar el reemplazo, devolver el nombre al contenedor anterior y arrancarlo.

El agente rechaza de forma explícita contratos que no puede preservar de manera segura, entre ellos:

- `--rm`/auto-remove;
- publicación dinámica de todos los puertos;
- links Docker legacy;
- mounts de tipo desconocido;
- bindings sin puerto de host estable.

Los contratos con aliases personalizados, IPs estáticas, dispositivos, límites de recursos, healthchecks u opciones de seguridad no soportadas bloquean la actualización. El motivo aparece en el inventario y el preflight. Un preview exitoso no reemplaza una prueba de aplicación.

Los datos persisten solo si estaban en bind mounts o volúmenes. El filesystem escribible del contenedor anterior no se migra.

La recreación conserva la propagación de bind mounts, su modo read-only, el tamaño de memoria compartida y el driver/opciones de logging, incluso cuando provienen de los defaults del daemon. Las opciones avanzadas de mounts que todavía no pueden reconstruirse se rechazan antes de detener el contenedor. Los valores de las opciones de logging se redactan en el preview.

### Docker Compose

Para scope `service`:

```text
docker compose --project-directory <dir> -p <project> pull <service>
docker compose --project-directory <dir> -p <project> up -d --no-deps <service>
```

Para scope `stack`, omite el servicio y reconcilia el proyecto completo después de validar sus políticas. El scope `service` no inicia ni recrea dependencias; afecta todas las réplicas del servicio y exige que ninguna esté bloqueada.

El agente recupera los env-files de `com.docker.compose.project.environment_file` cuando están disponibles. Antes del pull y otra vez antes del up compara `docker compose --profile '*' config --hash <servicio>` con `com.docker.compose.config-hash` de los servicios desplegados. Un hash ausente o distinto bloquea la operación, incluso si el archivo es válido. Esto detecta env-files perdidos, variables externas no reconstruidas y cambios de configuración. Restaurar los archivos y el contexto originales o desplegar intencionalmente los cambios con Compose fuera de DockPulse, y después refrescar inventario. El update de stack exige configuración desplegada verificable para cada servicio; no incorpora servicios nuevos sin ese contrato. DockPulse no genera un rollback Compose automático; ante fallo, revisar `docker compose ps`, logs y el archivo Compose antes de intervenir.

## Jobs, locks y auditoría

Cada acción crea un job con:

- actor de `X-DockPulse-User`;
- agente, contenedor y target lock;
- action, timestamps y resultado;
- correlation ID y eventos estructurados.

Solo puede existir un job `queued` o `running` por contenedor standalone. Todos los scopes Compose usan un lock por proyecto, para impedir que un stack y uno de sus servicios se actualicen simultáneamente. Un preview fallido libera su lock porque no cambia Docker. Para update y self-update, un rechazo explícito 4xx del agente deja el job en `failed` y libera el lock. Un timeout, una respuesta inválida o un error 5xx dejan la aceptación incierta: el job conserva su lock y registra una advertencia hasta verificar el resultado. El agente solo acepta una mutación a la vez, incluido self-update. Libera esa exclusión al terminar la mutación; el refresh de inventario posterior no bloquea nuevas operaciones. Repetir el mismo `control_job_id` y solicitud devuelve el job ya admitido sin volver a ejecutarlo mientras siga en su historial local (hasta 200 registros; no persiste tras reiniciar).

El agente reintenta la entrega del estado terminal, pero no hay outbox durable ni reconciliación automática en el MVP. Si el control estuvo caído durante todo el final de una operación, el job puede quedar activo aunque Docker haya terminado. Antes de tocar la base:

1. consultar el job y sus eventos en el control plane;
2. revisar los logs JSON del agente y el estado real de Docker/Compose;
3. respaldar SQLite y detener el control plane;
4. solo entonces reconciliar el job offline o restaurar el backup.

No existe un endpoint administrativo de force-unlock en el MVP. No cambiar un job a `failed` sin verificar primero que no haya una ejecución activa.

## Interrupción durante la recreación

El rollback de `docker run` solo se intenta mientras el proceso del agente sigue vivo. No hay journal durable ni recuperación automática al arrancar. Una caída del agente o del host tras detener/renombrar el original puede dejar el servicio apagado y el original bajo `<nombre>.dockpulse-backup`.

1. Detener nuevas mutaciones y verificar que ningún executor siga activo; self-update no debe usarse como recuperación.
2. Inspeccionar por ID el original, el candidato `.dockpulse-backup` y cualquier reemplazo. Revisar imagen, mounts y datos; no eliminar ni renombrar contenedores solo por el sufijo.
3. Tras respaldar los datos y elegir el contenedor correcto, detener/retirar el reemplazo fallido únicamente si se identificó con certeza, devolver el nombre original al candidato y arrancarlo con Docker. Si el original aún conserva su nombre, no hace falta renombrarlo.
4. Verificar la aplicación, refrescar inventario y reconciliar el job offline siguiendo la sección de locks. Si no se puede identificar el original, conservar ambos y recuperar desde el backup de aplicación.

## API de control plane

Base: `/api/v1`. La API humana depende del reverse proxy para autenticación. Estos ejemplos asumen localhost protegido.

```bash
DOCKPULSE_URL=http://127.0.0.1:8080
curl -fsS "$DOCKPULSE_URL/api/v1/agents"
curl -fsS "$DOCKPULSE_URL/api/v1/containers"
curl -fsS "$DOCKPULSE_URL/api/v1/jobs?limit=50"
```

Refresh:

```bash
curl -fsS -X POST \
  -H 'Content-Type: application/json' \
  -H 'X-DockPulse-User: operator@example' \
  -d '{}' \
  "$DOCKPULSE_URL/api/v1/agents/lxc-101/refresh"
```

Dry-run y update explícito:

```bash
CONTAINER_ID='lxc-101:docker-id'

curl -fsS \
  "$DOCKPULSE_URL/api/v1/containers/$CONTAINER_ID/preflight?scope=container"

curl -fsS -X POST \
  -H 'Content-Type: application/json' \
  -H 'X-DockPulse-User: operator@example' \
  -d '{"scope":"container"}' \
  "$DOCKPULSE_URL/api/v1/containers/$CONTAINER_ID/dry-run"

curl -fsS -X POST \
  -H 'Content-Type: application/json' \
  -H 'X-DockPulse-User: operator@example' \
  -d '{"scope":"container","confirm":true}' \
  "$DOCKPULSE_URL/api/v1/containers/$CONTAINER_ID/update"
```

Scopes válidos: `container` para Docker run; `service` o `stack` para Compose.

Endpoints principales:

| Método y path                                                       | Propósito                                                        |
| ------------------------------------------------------------------- | ---------------------------------------------------------------- |
| `GET /health`                                                       | salud del control                                                |
| `POST /agents/register`                                             | bootstrap de agente                                              |
| `POST /agents/heartbeat`                                            | heartbeat HMAC del agente                                        |
| `GET /agents`, `GET /agents/:id`                                    | fleet                                                            |
| `DELETE /agents/:id?confirm=true`                                   | desregistro explícito; el historial referenciado puede impedirlo |
| `POST /agents/:id/refresh`                                          | refresh y evaluación                                             |
| `POST /agents/:id/self-update`                                      | self-update opt-in del Agent                                     |
| `GET /system`                                                       | versión actual, target y Agents                                  |
| `GET /agents/:id/containers`                                        | inventario por agente                                            |
| `GET /containers`, `GET /containers/:id`                            | inventario global/detalle                                        |
| `GET /containers/:id/preflight`                                      | checklist de elegibilidad por scope                              |
| `POST /containers/:id/dry-run`                                      | plan validado                                                    |
| `POST /containers/:id/update`                                       | update con confirmación                                          |
| `POST /containers/:id/ignore\|unignore\|protect\|unprotect`         | política individual                                              |
| `POST /containers/:id/allow-sensitive\|block-sensitive`            | permitir o bloquear updates de un servicio con datos desde el manager |
| `POST /stacks/:agent/:project/ignore\|unignore\|protect\|unprotect` | política de stack                                                |
| `GET /jobs`, `GET /jobs/:id`                                        | historial/detalle                                                |
| `GET /jobs/:id/logs`                                                | eventos persistidos JSON                                         |
| `GET /jobs/:id/events`                                              | stream SSE                                                       |

La API del agente expone `/health`, `/inventory`, `/heartbeat`, `/refresh`, `/dry-run`, `/update`, `/jobs/:id` y `/jobs/:id/logs`. Excepto `/health`, no está diseñada para uso humano directo: requiere firma HMAC completa y protección contra replay.

## Logs y diagnóstico

Server y Agents escriben JSON en stdout.

En el LXC Server:

```bash
docker compose \
  --env-file deploy/control.env \
  -f deploy/docker-compose.control.yml \
  logs -f --tail=200 dockpulse-control
```

En cada LXC Agent containerizado:

```bash
docker compose \
  --env-file deploy/agent.env \
  -f deploy/docker-compose.agent.yml \
  logs -f --tail=200 agent
```

En un LXC Agent instalado con systemd:

```bash
sudo journalctl -u dockpulse-agent -f -o cat
```

Para un diagnóstico inicial recopilar en el LXC correspondiente:

```bash
docker version
docker compose version
curl -i "$DOCKPULSE_URL/api/v1/health"
curl -fsS "$DOCKPULSE_URL/api/v1/agents"
curl -fsS "$DOCKPULSE_URL/api/v1/jobs?limit=20"
```

Revisar y redactar labels, URLs internas e IDs antes de compartir la salida.

## Troubleshooting

| Síntoma                              | Causa probable                                                                 | Comprobación/corrección                                                                       |
| ------------------------------------ | ------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------- |
| Control no inicia                    | encryption key inválida                                                        | Debe decodificar a exactamente 32 bytes                                                       |
| `address already in use`             | puerto 8080/9090 ocupado                                                       | Cambiar `DOCKPULSE_CONTROL_PORT` o `DOCKPULSE_AGENT_PORT`                                     |
| Registro devuelve 401                | bootstrap distinto                                                             | Comparar control y agente; reiniciar agente después de corregir                               |
| `unknown agent` en heartbeat         | secret o registro desincronizado                                               | Confirmar bootstrap válido y re-registrar con el mismo agent ID                               |
| Agente offline                       | flujo agente→control o control→agente bloqueado                                | Probar ambas URLs desde los hosts correspondientes                                            |
| `permission denied` en socket        | usuario fuera del grupo/GID Docker                                             | Revisar `ls -l /var/run/docker.sock` y `docker ps` como usuario del agente                    |
| Compose no administrable             | working dir ausente, fuera de allow-list o path distinto dentro del contenedor | Inspeccionar labels y montar la misma ruta absoluta read-only                                 |
| Error de digest/401 de registry      | registry privado o rate limit                                                  | El MVP solo soporta acceso anónimo; el estado de update queda desconocido                     |
| Update rechazado como sensible       | falta autorización                                                             | Habilitar updates en **Management policy** del servicio y refrescar el inventario con agentes actualizados |
| Update rechazado por policy          | ignored/protected/read-only                                                    | Cambiar una sola guarda de forma explícita y volver a dry-run                                 |
| Job queda running                    | evento terminal no entregado                                                   | Verificar Docker y logs del Agent; respaldar antes de reconciliar offline                     |
| La app falla aunque el job succeeded | DockPulse solo verificó estado running                                         | Revisar logs/health de aplicación y hacer rollback operativo                                  |

## Backup y recuperación

La base vive en el volumen `dockpulse-data` y usa WAL. Para un backup consistente simple:

1. detener `dockpulse-control` de forma limpia;
2. respaldar el volumen completo, no solo `dockpulse.db` si quedan archivos WAL/SHM;
3. guardar por separado `deploy/control.env` o, como mínimo, la encryption key;
4. volver a iniciar y comprobar `/health`.

Con Proxmox, un snapshot/backup consistente del volumen o LXC con el control detenido es la opción preferida. Probar restauraciones periódicamente en una instancia aislada y arrancar inicialmente con agentes read-only.

La encryption key no tiene rotación online en el MVP. No reemplazarla sobre una base existente. Re-registrar un Agent exige conservar su secreto actual: bootstrap no autoriza sustituir el secreto de otra identidad. No hay rotación online de agent secrets en este MVP. Cambiar solo la variable del agente provoca rechazo del registro; restaurar el secreto conocido. Una recuperación offline o alta de una identidad nueva debe preservar explícitamente el historial y las políticas del agente anterior; no borrar una identidad con jobs para eludir esta guarda. La rotación del bootstrap debe coordinarse en el control y en **todos** los agentes, porque lo reutilizan al volver a registrarse tras una pérdida de conectividad.

## Actualizar contenedores por lote

En **Inventory**, usar **Review all updates** para revisar todos los contenedores con una actualización detectada, o marcar contenedores y usar **Review selected**. **Select updates in view** respeta la búsqueda y el filtro actuales; **Review all updates** incluye todo el inventario.

La revisión muestra los excluidos y el motivo según las políticas y disponibilidad de cada agente. Un servicio Compose se ejecuta una sola vez, incluyendo sus réplicas. Confirmar la lista inicia actualizaciones de servicio o contenedor, una por vez; no actualiza stacks completos. Antes de cada operación se comprueba de nuevo el inventario y el preflight. Las políticas y locks del backend siguen aplicándose.

Los fallos confirmados se marcan como fallidos y el lote continúa. Un resultado incierto, la pérdida del seguimiento del job o un agente desconectado pausa únicamente los pendientes de ese agente; los otros hosts continúan. **Stop after current update** deja terminar la operación iniciada y no lanza las pendientes. Cada operación aceptada queda en **Jobs**, con un enlace desde el lote. El resumen distingue actualizados, fallidos y pendientes. **Review failed updates** vuelve a revisar solo los fallos confirmados y requiere otra confirmación; nunca reintenta automáticamente ni incluye agentes pausados. Revisar Jobs y la salud del agente antes de volver a seleccionar operaciones con resultado incierto.

La confirmación crea un lote persistente en SQLite y abre **Batch progress**. El servidor ejecuta la cola: se puede abrir **View job**, volver mediante **Back to batch progress**, recargar o cerrar el navegador sin perder el progreso ni detener las operaciones pendientes. **Inventory** y **Activity** muestran los últimos 50 lotes guardados con enlaces al detalle. Los lotes anteriores a esta versión no tienen agrupación persistente; sus jobs siguen en Activity.

Solo se admite un lote activo a la vez. El servidor revalida políticas y comprueba que no haya otra mutación activa o sin resolver en el agente antes de despachar. Cada intento se guarda antes del envío; tras un reinicio se consulta el job ya creado, sin reenviarlo. Una interrupción entre guardar el intento y registrar el job se marca como incierta y pausa ese agente. Si un job no termina en 25 minutos, se pausa ese agente y se continúa en otros hosts; el lock del job no se elimina automáticamente.

**Stop after current update** se guarda en el servidor y deja terminar el job iniciado. Repetir la petición de creación con el mismo identificador y selección devuelve el mismo lote. El resumen de actualizados, fallidos, pendientes y omitidos permanece disponible después de terminar. Los pendientes con resultado incierto requieren revisar Jobs antes de seleccionarlos en un lote nuevo.

Al volver a una versión anterior del control sin soporte de lotes, la cola deja de procesarse, aunque los jobs enviados pueden seguir ejecutándose. Revisar el estado antes de volver a iniciar operaciones; conservar la base SQLite para recuperar el lote al reinstalar una versión compatible.

### Rechazos del agente y versión de Compose

Los rechazos explícitos 4xx del agente conservan su código en la API del control. El lote los trata como fallos confirmados; los errores de transporte, respuestas inválidas y errores 5xx siguen siendo inciertos y mantienen el bloqueo de ejecución.

La imagen del agente incluye Docker Compose 5.8.0 desde el release oficial, verificando su checksum al construirla. Una versión de Compose distinta puede calcular un `config-hash` diferente para los mismos archivos. Si aparece `Compose configuration differs`, comparar la versión y el hash del host y del agente con los del servicio desplegado. Aunque el error muestre dos versiones distintas de Compose, el hash por sí solo no distingue un cambio de formato de un cambio real en los archivos o en las variables de interpolación. Verificar los archivos y el contexto originales. Si la configuración es la esperada, planificar una recreación del servicio afectado con la misma versión de Compose que usa el agente (con copia de seguridad y una ventana de mantenimiento cuando corresponda), refrescar inventario y reintentar. DockPulse no omite la comprobación.
