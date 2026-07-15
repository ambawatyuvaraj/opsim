#!/usr/bin/env python3
"""Catalog wave 2 part 3 — DATA scenarios: real PostgreSQL in the cluster."""
import importlib.util, os as _os
spec = importlib.util.spec_from_file_location("g1",
    _os.path.join(_os.path.dirname(_os.path.abspath(__file__)), "lib.py"))
g = importlib.util.module_from_spec(spec); spec.loader.exec_module(g)
deploy, svc, http_probe, ready_probe, repo_probe = g.deploy, g.svc, g.http_probe, g.ready_probe, g.repo_probe
bug_body, task_body, emit = g.bug_body, g.task_body, g.emit
W_BUG_JUNIOR, W_BUG_MID, W_SENIOR = g.W_BUG_JUNIOR, g.W_BUG_MID, g.W_SENIOR

P = ("DATA", "Data Platform")
S = []

def pg_deploy(name="ordersdb", extra_env="", args="", init_cm="", mounts="", volumes="",
              readonly_data=False, replicas=1):
    data_mount = '            - { name: data, mountPath: /var/lib/postgresql/data' + (', readOnly: true' if readonly_data else '') + ' }\n'
    return f'''apiVersion: apps/v1
kind: Deployment
metadata:
  name: {name}
  namespace: default
  labels: {{ app: {name} }}
spec:
  replicas: {replicas}
  selector:
    matchLabels: {{ app: {name} }}
  template:
    metadata:
      labels: {{ app: {name} }}
    spec:
      containers:
        - name: postgres
          image: postgres:16-alpine
{args}          env:
            - {{ name: POSTGRES_PASSWORD, value: "acme-db-local" }}
            - {{ name: POSTGRES_DB, value: "orders" }}
{extra_env}          ports: [{{ containerPort: 5432 }}]
          volumeMounts:
{data_mount}{mounts}          readinessProbe:
            exec:
              command: ["pg_isready", "-U", "postgres"]
            initialDelaySeconds: 3
            periodSeconds: 3
            failureThreshold: 3
          resources:
            requests: {{ cpu: "50m", memory: "96Mi" }}
            limits: {{ cpu: "500m", memory: "384Mi" }}
      volumes:
        - {{ name: data, emptyDir: {{}} }}
{volumes}'''

def pg_probe(id, sql, db="orders", user="postgres", pod_selector="app=ordersdb", ok_exit=0, host=""):
    hostflag = f"-h {host} " if host else ""
    cmd = f"PGPASSWORD=acme-db-local psql {hostflag}-U {user} -d {db} -tAc \"{sql}\""
    return {"id": id, "kind": "exec", "params": {
        "namespace": "default", "pod_selector": pod_selector,
        "command": cmd, "expect_status": ok_exit, "timeout_s": 10, "retries": 3}}

def pg_probe_match(id, sql, must, db="orders", user="postgres", pod_selector="app=ordersdb"):
    p = pg_probe(id, sql, db=db, user=user, pod_selector=pod_selector)
    p["params"]["output_match"] = must
    return p

# 401 — wrong password in app secret
appinit = '''      initContainers:
        - name: db-connect-check
          image: postgres:16-alpine
          command: ["sh", "-c", "until PGPASSWORD=$DB_PASSWORD psql -h ordersdb.default.svc.cluster.local -U postgres -d orders -c 'select 1' >/dev/null 2>&1; do echo waiting for db auth; sleep 3; done"]
          env:
            - name: DB_PASSWORD
              valueFrom: { secretKeyRef: { name: orders-db-cred, key: password } }
'''
badsecret = '''apiVersion: v1
kind: Secret
metadata:
  name: orders-db-cred
  namespace: default
type: Opaque
stringData:
  password: "acme-db-loca1"
'''
goodsecret = badsecret.replace("acme-db-loca1", "acme-db-local")
orderapi = deploy("orders-api", init=appinit)
S.append(dict(sid="401-db-auth", title="Orders API stuck since the credential 'sync' — password auth failed",
  level="junior", minutes=25, project=P, issue_type="Bug",
  key="DATA-4919", prio="P1", labels=["postgres","secrets","authentication"],
  ticket_title="Orders API init blocked — database rejects the synced credential",
  summary="Someone hand-typed a password into a Secret during the vault sync. One character off.",
  body=bug_body(
    "Orders API pods never leave Init: the DB connection check loops on 'password authentication failed'. The credential Secret was 'synced from vault' by hand during Friday's change window.",
    "Acme Retail primary cluster; app orders-api → postgres ordersdb, secret orders-db-cred.",
    ["kubectl get pods -l app=orders-api — Init:0/1 forever.",
     "kubectl logs <pod> -c db-connect-check — auth failure against ordersdb.",
     "kubectl exec into ordersdb: psql with the DB's OWN password works. So the DB is fine — the Secret isn't.",
     "Compare the Secret's value with the database's actual credential source."],
    "app authenticates, init completes, pods Ready, HTTP 200.",
    "Fix the Secret (and restart the app so pods re-read it), commit the corrected manifest, and file for REAL vault sync automation — hands can't type."),
  tags=["postgres","secrets"], repo="orders-api", seed=2401,
  broken={"manifests/00-secret.yaml": badsecret,
          "manifests/05-db.yaml": pg_deploy() + "---\n" + svc("ordersdb", port=5432, target=5432),
          "manifests/10-app.yaml": orderapi + "---\n" + svc("orders-api")},
  repo_files={"k8s/secret.yaml": badsecret, "k8s/app.yaml": orderapi + "---\n" + svc("orders-api"),
              "README.md": "# orders-api\nDB credential in orders-db-cred; canonical value in the platform vault (here: acme-db-local).\n"},
  solution={"00-secret-fixed.yaml": goodsecret,
            "99-restart.sh": "#!/bin/sh\nkubectl -n default rollout restart deploy/orders-api\nkubectl -n default rollout status deploy/orders-api --timeout=180s\n"},
  repo_fix={"k8s/secret.yaml": goodsecret},
  probes=[http_probe("orders-api"), ready_probe("orders-api"),
          repo_probe("orders-api", "k8s/secret.yaml", r'acme-db-local"?\s*$')],
  sym=["orders-api-http-200", "orders-api-ready"], root=["orders-api-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["The init container's logs name the exact failure class: authentication.",
         "Test the DB with its own credential from inside the DB pod — isolate which side is wrong.",
         "Diff the secret against the canonical value character by character. Then automate the sync."]))

# 402 — StatefulSet volumeClaimTemplate bad storage class
sts_bad = '''apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: metricsdb
  namespace: default
spec:
  serviceName: metricsdb
  replicas: 1
  selector:
    matchLabels: { app: metricsdb }
  template:
    metadata:
      labels: { app: metricsdb }
    spec:
      containers:
        - name: postgres
          image: postgres:16-alpine
          env:
            - { name: POSTGRES_PASSWORD, value: "acme-db-local" }
            - { name: PGDATA, value: "/var/lib/postgresql/data/pgdata" }
          ports: [{ containerPort: 5432 }]
          volumeMounts:
            - { name: data, mountPath: /var/lib/postgresql/data }
          readinessProbe:
            exec:
              command: ["pg_isready", "-U", "postgres"]
            initialDelaySeconds: 3
            periodSeconds: 3
          resources:
            requests: { cpu: "50m", memory: "96Mi" }
            limits: { cpu: "500m", memory: "384Mi" }
  volumeClaimTemplates:
    - metadata:
        name: data
      spec:
        storageClassName: io2-encrypted
        accessModes: [ReadWriteOnce]
        resources:
          requests: { storage: 1Gi }
'''
sts_good = sts_bad.replace("storageClassName: io2-encrypted", "storageClassName: standard")
headless = '''apiVersion: v1
kind: Service
metadata:
  name: metricsdb
  namespace: default
spec:
  clusterIP: None
  selector: { app: metricsdb }
  ports: [{ port: 5432, targetPort: 5432 }]
'''
cleanup402 = '''#!/bin/sh
kubectl -n default delete sts metricsdb --ignore-not-found
kubectl -n default delete pvc data-metricsdb-0 --ignore-not-found
'''
S.append(dict(sid="402-sts-storageclass", title="Metrics DB won't start on the new cluster — claim template names a foreign class",
  level="mid", minutes=30, project=P, issue_type="Bug",
  key="DATA-4926", prio="P2", labels=["statefulset","storageclass","pvc"],
  ticket_title="metricsdb-0 Pending — StatefulSet claim template references io2-encrypted",
  summary="The StatefulSet was copied from the cloud cluster. Its storage class doesn't exist here — and claim templates are immutable.",
  body=bug_body(
    "The metrics DB StatefulSet never starts: metricsdb-0 is Pending with an unbound claim. The volumeClaimTemplate demands storage class 'io2-encrypted' (the cloud cluster's class). This cluster offers 'standard'.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get pods metricsdb-0 — Pending.",
     "kubectl get pvc — data-metricsdb-0 Pending; describe it: no such storage class.",
     "kubectl get storageclass — what exists HERE.",
     "Try editing the StatefulSet's claim template. Read the error carefully — it will refuse."],
    "the claim binds on this cluster's class; metricsdb-0 Running and Ready.",
    "Claim templates are immutable: delete the StatefulSet AND the orphaned PVC, re-create with the correct class, verify, commit. Note the portability trap in the repo."),
  tags=["statefulset","storage"], repo="metricsdb", seed=2402,
  broken={"manifests/00-headless.yaml": headless, "manifests/10-sts.yaml": sts_bad},
  repo_files={"k8s/sts.yaml": sts_bad, "k8s/headless.yaml": headless,
              "README.md": "# metricsdb\nPortability note: storage classes differ per cluster (cloud: io2-encrypted, local: standard).\n"},
  solution={"00-cleanup.sh": cleanup402, "10-sts-fixed.yaml": sts_good},
  repo_fix={"k8s/sts.yaml": sts_good},
  probes=[{"id": "metricsdb-ready", "kind": "k8s-resource", "params": {
            "group": "apps", "version": "v1", "resource": "statefulsets",
            "name": "metricsdb", "namespace": "default",
            "assert": "status.readyReplicas == spec.replicas", "retries": 3, "timeout_s": 10}},
          pg_probe("metricsdb-sql", "select 1", db="postgres", pod_selector="app=metricsdb"),
          repo_probe("metricsdb", "k8s/sts.yaml", r'storageClassName: standard')],
  sym=["metricsdb-ready", "metricsdb-sql"], root=["metricsdb-fix-in-repo"], weights=W_BUG_MID,
  hints=["Pod Pending because its PVC is Pending. Describe the CLAIM.",
         "The class it wants doesn't exist here. Which ones do?",
         "StatefulSet claim templates are immutable — and the bad PVC outlives the StatefulSet. Both must go."]))

# 403 — failed migration blocks release
mig_bad_cm = '''apiVersion: v1
kind: ConfigMap
metadata:
  name: orders-migrations
  namespace: default
data:
  0002_add_refunds.sql: |
    CREATE TABEL refunds (
      id SERIAL PRIMARY KEY,
      order_id INT NOT NULL,
      amount_cents INT NOT NULL
    );
    INSERT INTO schema_migrations (version) VALUES ('0002');
'''
mig_good_cm = mig_bad_cm.replace("CREATE TABEL", "CREATE TABLE")
mig_job = '''apiVersion: batch/v1
kind: Job
metadata:
  name: orders-migrate-0002
  namespace: default
spec:
  backoffLimit: 3
  template:
    spec:
      restartPolicy: Never
      containers:
        - name: migrate
          image: postgres:16-alpine
          command: ["sh", "-c", "until pg_isready -h ordersdb.default.svc.cluster.local -U postgres; do sleep 2; done; PGPASSWORD=acme-db-local psql -h ordersdb.default.svc.cluster.local -U postgres -d orders -v ON_ERROR_STOP=1 -c 'CREATE TABLE IF NOT EXISTS schema_migrations (version text primary key)' -f /migrations/0002_add_refunds.sql"]
          volumeMounts:
            - { name: mig, mountPath: /migrations }
      volumes:
        - name: mig
          configMap: { name: orders-migrations }
'''
S.append(dict(sid="403-failed-migration", title="Refunds launch blocked — migration 0002 dies on a typo",
  level="mid", minutes=35, project=P, issue_type="Bug",
  key="DATA-4934", prio="P1", labels=["postgres","migration","schema","release-blocker"],
  ticket_title="Migration 0002 failing — refunds table never created, launch gate red",
  summary="One transposed letter in DDL. The whole refunds launch is standing behind it.",
  body=bug_body(
    "The refunds feature launch is gated on schema migration 0002, which has failed all retries. The refunds table doesn't exist; the launch checklist is red; the migration Job has given up.",
    "Acme Retail primary cluster; ordersdb (postgres), migration Job orders-migrate-0002.",
    ["kubectl get jobs — orders-migrate-0002 Failed.",
     "kubectl logs job/orders-migrate-0002 — psql reports the exact syntax error and position.",
     "Read migration 0002 in the repo. DDL is unforgiving about spelling.",
     "Verify current DB state: does the refunds table exist? Does schema_migrations record 0002?"],
    "migration applies cleanly: refunds table exists, version 0002 recorded, Job Complete.",
    "Fix the DDL in the repo (migrations are code!), delete the failed Job, re-run it, verify table + version row, push the corrected migration."),
  tags=["postgres","migration"], repo="orders-migrations", seed=2403,
  broken={"manifests/00-mig-cm.yaml": mig_bad_cm,
          "manifests/05-db.yaml": pg_deploy() + "---\n" + svc("ordersdb", port=5432, target=5432),
          "manifests/10-job.yaml": mig_job},
  repo_files={"migrations/0002_add_refunds.sql": "CREATE TABEL refunds (\n  id SERIAL PRIMARY KEY,\n  order_id INT NOT NULL,\n  amount_cents INT NOT NULL\n);\nINSERT INTO schema_migrations (version) VALUES ('0002');\n",
              "README.md": "# orders-migrations\nMigrations run via the orders-migrate-* Jobs, mounted from the ConfigMap.\n"},
  solution={"00-migrate.sh": "#!/bin/sh\nset -e\nkubectl -n default exec deploy/ordersdb -- sh -c \"PGPASSWORD=acme-db-local psql -U postgres -d orders -v ON_ERROR_STOP=1 -c 'CREATE TABLE IF NOT EXISTS schema_migrations (version text primary key)' -c 'CREATE TABLE IF NOT EXISTS refunds (id SERIAL PRIMARY KEY, order_id INT NOT NULL, amount_cents INT NOT NULL)' -c \\\"INSERT INTO schema_migrations (version) VALUES ('0002') ON CONFLICT DO NOTHING\\\"\"\n"},
  repo_fix={"migrations/0002_add_refunds.sql": "CREATE TABLE refunds (\n  id SERIAL PRIMARY KEY,\n  order_id INT NOT NULL,\n  amount_cents INT NOT NULL\n);\nINSERT INTO schema_migrations (version) VALUES ('0002');\n"},
  probes=[pg_probe_match("refunds-table", "select count(*) from refunds", r'^0$'),
          pg_probe_match("migration-recorded", "select version from schema_migrations where version='0002'", r'0002'),
          repo_probe("orders-migrations", "migrations/0002_add_refunds.sql", r'CREATE TABLE refunds')],
  sym=["refunds-table", "migration-recorded"], root=["orders-migrations-fix-in-repo"], weights=W_BUG_MID,
  hints=["psql's error message includes the line and the offending token.",
         "Fix the SOURCE migration, not the database by hand — the next environment replays the file.",
         "Jobs are immutable: delete the failed one, re-create after fixing the ConfigMap.",
         "Verify like a DBA: table exists AND the version row is recorded."]))

# 404 — connection exhaustion
initdb_users = '''apiVersion: v1
kind: ConfigMap
metadata:
  name: ordersdb-init
  namespace: default
data:
  01-roles.sql: |
    CREATE ROLE app_user LOGIN PASSWORD 'app-pass' NOSUPERUSER;
    GRANT CONNECT ON DATABASE orders TO app_user;
'''
hog = '''---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: report-workers
  namespace: default
  labels: { app: report-workers }
spec:
  replicas: 1
  selector:
    matchLabels: { app: report-workers }
  template:
    metadata:
      labels: { app: report-workers }
    spec:
      containers:
        - name: worker
          image: postgres:16-alpine
          command: ["sh", "-c"]
          args:
            - |
              until pg_isready -h ordersdb.default.svc.cluster.local -U postgres; do sleep 2; done
              echo "opening report connections (pool misconfigured: no upper bound)"
              for i in 1 2 3 4 5; do
                PGPASSWORD=app-pass psql -h ordersdb.default.svc.cluster.local -U app_user -d orders -c 'select pg_sleep(100000)' &
              done
              wait
          resources:
            requests: { cpu: "25m", memory: "48Mi" }
            limits: { cpu: "200m", memory: "128Mi" }
'''
db404_bad = pg_deploy(args='          args: ["-c", "max_connections=8", "-c", "superuser_reserved_connections=3"]\n',
                      mounts='            - { name: init, mountPath: /docker-entrypoint-initdb.d }\n',
                      volumes='        - name: init\n          configMap: { name: ordersdb-init }\n')
db404_good = db404_bad.replace('max_connections=8', 'max_connections=100')
S.append(dict(sid="404-conn-exhausted", title="'FATAL: remaining connection slots reserved' — orders DB full",
  level="senior", minutes=40, project=P, issue_type="Incident",
  key="DATA-4941", prio="P1", labels=["postgres","connections","pooling","production-issue"],
  ticket_title="ordersdb refusing app connections — connection slots exhausted by report workers",
  summary="The report pool has no upper bound; the database has a low one. Applications lose that fight.",
  body=bug_body(
    "Application connections to ordersdb fail with 'remaining connection slots are reserved'. The DB runs max_connections=8 (a 'temporary' setting from the last incident, three months old). The new report workers hold five idle-in-transaction connections, permanently.",
    "Acme Retail primary cluster; ordersdb (postgres, max_connections=8), report-workers holding 5.",
    ["From the DB pod: psql as app_user — FATAL, no slots.",
     "As postgres (superuser slots are reserved): SELECT count(*), usename FROM pg_stat_activity GROUP BY usename;",
     "Who holds what? SELECT state, count(*) FROM pg_stat_activity GROUP BY state;",
     "Read the DB's max_connections and the workers' pool behavior."],
    "app connections succeed reliably; capacity sized for workers + app + headroom.",
    "Raise max_connections to a sized value (the 8 was incident debris), restart the DB, verify app connects, commit — and file the unbounded worker pool as a follow-up."),
  tags=["postgres","connections"], repo="ordersdb", seed=2404,
  broken={"manifests/00-init.yaml": initdb_users,
          "manifests/05-db.yaml": db404_bad + "---\n" + svc("ordersdb", port=5432, target=5432) + hog},
  repo_files={"k8s/db.yaml": db404_bad + "---\n" + svc("ordersdb", port=5432, target=5432),
              "README.md": "# ordersdb\nWARNING in change log: max_connections=8 was a TEMPORARY incident mitigation (2025-08).\n"},
  solution={"00-db-fixed.yaml": db404_good,
            "99-restart.sh": "#!/bin/sh\nkubectl -n default rollout restart deploy/ordersdb\nkubectl -n default rollout status deploy/ordersdb --timeout=180s\nsleep 8\n"},
  repo_fix={"k8s/db.yaml": db404_good + "---\n" + svc("ordersdb", port=5432, target=5432)},
  probes=[pg_probe("app-can-connect", "select 1", user="app_user", host="ordersdb.default.svc.cluster.local"),
          ready_probe("ordersdb"),
          repo_probe("ordersdb", "k8s/db.yaml", r'max_connections=100')],
  sym=["app-can-connect"], root=["ordersdb-fix-in-repo"], weights=W_SENIOR,
  hints=["Superuser slots are reserved — use them to look INSIDE while apps are locked out.",
         "pg_stat_activity: who, how many, what state. Follow the idle-in-transaction trail.",
         "Two bugs: a starvation limit AND an unbounded pool. Fix capacity now, file the pool.",
         "psql as the APP user is your verification, not psql as postgres."]))
# note: app_user probe needs PGPASSWORD app-pass:
S[-1]["probes"][0]["params"]["command"] = "PGPASSWORD=app-pass psql -h ordersdb.default.svc.cluster.local -U app_user -d orders -tAc \"select 1\""

# 405 — read-only data mount
db405_bad = pg_deploy(name="sessionsdb", readonly_data=True).replace('POSTGRES_DB, value: "orders"', 'POSTGRES_DB, value: "sessions"')
db405_good = pg_deploy(name="sessionsdb").replace('POSTGRES_DB, value: "orders"', 'POSTGRES_DB, value: "sessions"')
S.append(dict(sid="405-readonly-data", title="Sessions DB crash: 'Read-only file system' — the hardening went one mount too far",
  level="junior", minutes=25, project=P, issue_type="Bug",
  key="DATA-4948", prio="P1", labels=["postgres","volumes","security-hardening"],
  ticket_title="sessionsdb crash-looping — data directory mounted read-only",
  summary="The security sweep set readOnly on every volume mount it found. Databases write. That's the job.",
  body=bug_body(
    "sessionsdb crash-loops since the container-hardening sweep (change #8032) marked ALL volume mounts readOnly. initdb dies instantly: 'Read-only file system'.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get pods -l app=sessionsdb — CrashLoopBackOff.",
     "kubectl logs <pod> --previous — initdb cannot write PGDATA.",
     "kubectl get deploy sessionsdb -o yaml — find the mount and its readOnly flag."],
    "data volume writable; postgres initializes; pod Ready; queries served.",
    "Un-set readOnly on the DATA mount only (hardening stays for config mounts), verify, commit — and add a database exception note to the hardening standard."),
  tags=["postgres","volumes"], repo="sessionsdb", seed=2405,
  broken={"manifests/db.yaml": db405_bad + "---\n" + svc("sessionsdb", port=5432, target=5432)},
  repo_files={"k8s/db.yaml": db405_bad + "---\n" + svc("sessionsdb", port=5432, target=5432),
              "README.md": "# sessionsdb\nHardening standard v2 applied (see change #8032).\n"},
  solution={"00-db-fixed.yaml": db405_good},
  repo_fix={"k8s/db.yaml": db405_good + "---\n" + svc("sessionsdb", port=5432, target=5432)},
  probes=[ready_probe("sessionsdb"),
          pg_probe("sessionsdb-sql", "select 1", db="sessions", pod_selector="app=sessionsdb"),
          repo_probe("sessionsdb", "k8s/db.yaml", r'mountPath: /var/lib/postgresql/data \}')],
  sym=["sessionsdb-ready", "sessionsdb-sql"], root=["sessionsdb-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["The previous logs say it plainly: read-only file system, at PGDATA.",
         "Hardening is per-mount, not per-pod. Which mount must a database write?",
         "Fix the one flag; leave the rest of the hardening intact."]))

# 406 — wrong database name
db406_bad = pg_deploy(name="profilesdb").replace('POSTGRES_DB, value: "orders"', 'POSTGRES_DB, value: "app"')
db406_good = pg_deploy(name="profilesdb").replace('POSTGRES_DB, value: "orders"', 'POSTGRES_DB, value: "profiles"')
S.append(dict(sid="406-wrong-dbname", title="Profiles service reports its database does not exist",
  level="junior", minutes=25, project=P, issue_type="Bug",
  key="DATA-4955", prio="P2", labels=["postgres","configuration","provisioning"],
  ticket_title="profilesdb provisioned with the wrong database name — consumers expect 'profiles'",
  summary="The provisioning template's default ('app') shipped instead of the service contract ('profiles').",
  body=bug_body(
    "Every consumer of profilesdb fails with: FATAL database profiles does not exist. The instance is healthy — it just bootstrapped the template default database name instead of the contracted one.",
    "Acme Retail primary cluster; profilesdb; consumer contract: database name 'profiles'.",
    ["From any client: psql -d profiles → FATAL does not exist.",
     "kubectl exec into profilesdb: psql -l — what databases DID bootstrap?",
     "kubectl get deploy profilesdb -o yaml — read POSTGRES_DB."],
    "database 'profiles' exists and accepts queries; contract restored.",
    "Fix POSTGRES_DB and re-roll (bootstrap env only applies to a fresh data dir — this instance is ephemeral-storage, so a restart re-inits), verify psql -d profiles, commit."),
  tags=["postgres","configuration"], repo="profilesdb", seed=2406,
  broken={"manifests/db.yaml": db406_bad + "---\n" + svc("profilesdb", port=5432, target=5432)},
  repo_files={"k8s/db.yaml": db406_bad + "---\n" + svc("profilesdb", port=5432, target=5432),
              "README.md": "# profilesdb\nService contract: consumers connect to database 'profiles'.\n"},
  solution={"00-db-fixed.yaml": db406_good},
  repo_fix={"k8s/db.yaml": db406_good + "---\n" + svc("profilesdb", port=5432, target=5432)},
  probes=[pg_probe("profiles-db-exists", "select 1", db="profiles", pod_selector="app=profilesdb"),
          ready_probe("profilesdb"),
          repo_probe("profilesdb", "k8s/db.yaml", r'POSTGRES_DB, value: "profiles"')],
  sym=["profiles-db-exists"], root=["profilesdb-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["psql -l inside the instance lists what actually exists.",
         "POSTGRES_DB only acts at FIRST boot of an empty data dir — know your bootstrap semantics.",
         "This instance uses ephemeral storage, so a corrected spec re-bootstraps on rollout."]))

# 407 — backup job wrong host
bk_bad = '''apiVersion: batch/v1
kind: Job
metadata:
  name: backup-manual
  namespace: default
spec:
  backoffLimit: 2
  template:
    spec:
      restartPolicy: Never
      containers:
        - name: dump
          image: postgres:16-alpine
          command: ["sh", "-c", "PGPASSWORD=acme-db-local pg_dump -h ordersdb-primary.default.svc.cluster.local -U postgres -d orders -f /tmp/orders.sql && echo BACKUP_OK && wc -c /tmp/orders.sql"]
'''
bk_good = bk_bad.replace("ordersdb-primary.default.svc.cluster.local", "ordersdb.default.svc.cluster.local")
S.append(dict(sid="407-backup-host", title="Nightly backups have silently failed for 11 days",
  level="mid", minutes=30, project=P, issue_type="Bug",
  key="DATA-4962", prio="P1", labels=["postgres","backup","pg_dump","silent-failure"],
  ticket_title="orders backup job failing since the DB rename — dumping from a host that no longer exists",
  summary="The database was renamed in the consolidation. The backup job kept dumping from the old name — and nobody watched it fail.",
  body=bug_body(
    "The audit found the last successful orders backup is 11 days old — exactly when the DB service was renamed from ordersdb-primary to ordersdb. The backup Job has failed every night since: could not translate host name.",
    "Acme Retail primary cluster; backup Job backup-manual, target ordersdb.",
    ["kubectl get jobs — backup-manual Failed.",
     "kubectl logs job/backup-manual — could not translate host name 'ordersdb-primary...'.",
     "kubectl get svc — what is the database's service actually called since the consolidation?"],
    "a backup Job completes: pg_dump succeeds against the live service, BACKUP_OK logged.",
    "Fix the host (Jobs are immutable: delete + re-create), confirm a successful dump, commit the corrected job — and add backup-success monitoring so 11 silent days can never happen again."),
  tags=["postgres","backup"], repo="backups", seed=2407,
  broken={"manifests/05-db.yaml": pg_deploy() + "---\n" + svc("ordersdb", port=5432, target=5432),
          "manifests/10-backup.yaml": bk_bad},
  repo_files={"k8s/backup-job.yaml": bk_bad,
              "README.md": "# backups\nNightly logical dumps of ordersdb. (Renamed from ordersdb-primary in the consolidation.)\n"},
  solution={"00-backup-fixed.yaml": bk_good},
  repo_fix={"k8s/backup-job.yaml": bk_good},
  probes=[{"id": "backup-succeeded", "kind": "k8s-resource", "params": {
            "group": "batch", "version": "v1", "resource": "jobs",
            "name": "backup-manual", "namespace": "default",
            "assert": "status.succeeded >= 1", "retries": 3, "timeout_s": 10}},
          ready_probe("ordersdb"),
          repo_probe("backups", "k8s/backup-job.yaml", r'-h ordersdb\.default')],
  sym=["backup-succeeded"], root=["backups-fix-in-repo"], weights=W_BUG_MID,
  hints=["Read the job's logs; DNS says the old name plainly.",
         "Renames ripple. grep every consumer of the old hostname.",
         "A backup that fails silently is worse than no backup — it lies. Monitor completions."]))

# 408 — missing grants
init408_bad = '''apiVersion: v1
kind: ConfigMap
metadata:
  name: catalogdb-init
  namespace: default
data:
  01-schema.sql: |
    CREATE ROLE catalog_ro LOGIN PASSWORD 'ro-pass' NOSUPERUSER;
    CREATE TABLE products (id SERIAL PRIMARY KEY, sku TEXT NOT NULL, price_cents INT NOT NULL);
    INSERT INTO products (sku, price_cents) VALUES ('SKU-001', 1999), ('SKU-002', 4999);
'''
init408_good = init408_bad.replace('''    INSERT INTO products (sku, price_cents) VALUES ('SKU-001', 1999), ('SKU-002', 4999);
''','''    INSERT INTO products (sku, price_cents) VALUES ('SKU-001', 1999), ('SKU-002', 4999);
    GRANT SELECT ON products TO catalog_ro;
''')
db408 = pg_deploy(name="catalogdb",
  mounts='            - { name: init, mountPath: /docker-entrypoint-initdb.d }\n',
  volumes='        - name: init\n          configMap: { name: catalogdb-init }\n').replace(
  'POSTGRES_DB, value: "orders"', 'POSTGRES_DB, value: "catalog"')
S.append(dict(sid="408-missing-grant", title="Read-only consumers get 'permission denied for table products'",
  level="mid", minutes=30, project=P, issue_type="Bug",
  key="DATA-4969", prio="P2", labels=["postgres","grants","least-privilege"],
  ticket_title="catalog_ro role can log in but cannot read — schema shipped without grants",
  summary="Least-privilege done half-way: the read-only role exists, owns nothing, and can read nothing.",
  body=bug_body(
    "The pricing team's read-only integration fails: permission denied for table products. The catalog_ro role authenticates fine — the schema bootstrap created the role and the tables but never granted SELECT.",
    "Acme Retail primary cluster; catalogdb, role catalog_ro.",
    ["From the DB pod: PGPASSWORD=ro-pass psql -h 127.0.0.1 -U catalog_ro -d catalog -c 'select * from products' — permission denied.",
     "As postgres: \\\\dp products — read the access privileges column. Empty for catalog_ro.",
     "Read the bootstrap SQL in the repo: role ✓, table ✓, GRANT … ?"],
    "catalog_ro can SELECT from products (and only SELECT); integration green.",
    "Add the GRANT to the bootstrap SQL (fix the SOURCE), re-roll to re-bootstrap, verify as the ro role, push."),
  tags=["postgres","grants"], repo="catalogdb", seed=2408,
  broken={"manifests/00-init.yaml": init408_bad,
          "manifests/10-db.yaml": db408 + "---\n" + svc("catalogdb", port=5432, target=5432)},
  repo_files={"sql/01-schema.sql": init408_bad.split("01-schema.sql: |\n")[1].replace("    ", "", 1).replace("\n    ", "\n"),
              "README.md": "# catalogdb\nBootstrap SQL in sql/ mirrors the ConfigMap. Least privilege: ro roles get SELECT only.\n"},
  solution={"00-grant.sh": "#!/bin/sh\nset -e\nkubectl -n default exec deploy/catalogdb -- psql -U postgres -d catalog -c 'GRANT SELECT ON products TO catalog_ro'\n"},
  repo_fix={"sql/01-schema.sql": "CREATE ROLE catalog_ro LOGIN PASSWORD 'ro-pass' NOSUPERUSER;\nCREATE TABLE products (id SERIAL PRIMARY KEY, sku TEXT NOT NULL, price_cents INT NOT NULL);\nINSERT INTO products (sku, price_cents) VALUES ('SKU-001', 1999), ('SKU-002', 4999);\nGRANT SELECT ON products TO catalog_ro;\n"},
  probes=[pg_probe_match("ro-can-select", "select count(*) from products", r'^2$',
                         db="catalog", user="catalog_ro", pod_selector="app=catalogdb"),
          ready_probe("catalogdb"),
          repo_probe("catalogdb", "sql/01-schema.sql", r'GRANT SELECT ON products TO catalog_ro')],
  sym=["ro-can-select"], root=["catalogdb-fix-in-repo"], weights=W_BUG_MID,
  hints=["Login works, SELECT doesn't: that's grants, not auth.",
         "\\\\dp shows the ACLs. An empty column is your answer.",
         "Fix the bootstrap SQL, not the live DB — replayability is the point."]))
S[-1]["probes"][0]["params"]["command"] = "PGPASSWORD=ro-pass psql -h 127.0.0.1 -U catalog_ro -d catalog -tAc \"select count(*) from products\""

# 409 — initdb script typo
init409_bad = '''apiVersion: v1
kind: ConfigMap
metadata:
  name: eventsdb-init
  namespace: default
data:
  01-schema.sql: |
    CREATE TABEL events (id BIGSERIAL PRIMARY KEY, kind TEXT, at TIMESTAMPTZ DEFAULT now());
'''
init409_good = init409_bad.replace("CREATE TABEL", "CREATE TABLE")
db409 = pg_deploy(name="eventsdb",
  mounts='            - { name: init, mountPath: /docker-entrypoint-initdb.d }\n',
  volumes='        - name: init\n          configMap: { name: eventsdb-init }\n').replace(
  'POSTGRES_DB, value: "orders"', 'POSTGRES_DB, value: "events"')
S.append(dict(sid="409-initdb-typo", title="Events DB bootstraps, executes its init script, and dies",
  level="junior", minutes=25, project=P, issue_type="Bug",
  key="DATA-4975", prio="P2", labels=["postgres","initdb","bootstrap"],
  ticket_title="eventsdb crash-looping — bootstrap SQL aborts the entrypoint",
  summary="The image runs every file in docker-entrypoint-initdb.d and treats failure as fatal. One typo, no database.",
  body=bug_body(
    "eventsdb never comes up. The postgres entrypoint initializes, runs the mounted bootstrap SQL, hits a syntax error, and exits — every restart repeats the cycle on a fresh empty volume.",
    "Acme Retail primary cluster, namespace default.",
    ["kubectl get pods -l app=eventsdb — CrashLoopBackOff (slowish cycle: initdb runs each time).",
     "kubectl logs <pod> --previous — the entrypoint shows the failing statement verbatim.",
     "Compare with migration DATA-4934: same disease, different organ."],
    "bootstrap completes, events table exists, pod Ready.",
    "Fix the SQL in the repo, apply the corrected ConfigMap, restart to re-bootstrap, verify the table, push."),
  tags=["postgres","bootstrap"], repo="eventsdb", seed=2409,
  broken={"manifests/00-init.yaml": init409_bad,
          "manifests/10-db.yaml": db409 + "---\n" + svc("eventsdb", port=5432, target=5432)},
  repo_files={"sql/01-schema.sql": "CREATE TABEL events (id BIGSERIAL PRIMARY KEY, kind TEXT, at TIMESTAMPTZ DEFAULT now());\n",
              "README.md": "# eventsdb\nBootstrap runs from docker-entrypoint-initdb.d (mounted ConfigMap; mirrored in sql/).\n"},
  solution={"00-init-fixed.yaml": init409_good,
            "99-restart.sh": "#!/bin/sh\nkubectl -n default rollout restart deploy/eventsdb\nkubectl -n default rollout status deploy/eventsdb --timeout=180s\nsleep 8\n"},
  repo_fix={"sql/01-schema.sql": "CREATE TABLE events (id BIGSERIAL PRIMARY KEY, kind TEXT, at TIMESTAMPTZ DEFAULT now());\n"},
  probes=[pg_probe("events-table", "select count(*) from events", db="events", pod_selector="app=eventsdb"),
          ready_probe("eventsdb"),
          repo_probe("eventsdb", "sql/01-schema.sql", r'CREATE TABLE events')],
  sym=["events-table", "eventsdb-ready"], root=["eventsdb-fix-in-repo"], weights=W_BUG_JUNIOR,
  hints=["The entrypoint prints the exact failing SQL before dying.",
         "Ephemeral volume = the bad script replays on every restart. Fixing the pod fixes nothing; fix the script.",
         "Update ConfigMap AND the repo mirror — they must not drift."]))

for sc in S:
    emit(sc)
print("part 3 (DATA):", len(S))
