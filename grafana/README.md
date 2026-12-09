# Grafana-Dashboard "Mailcow – Übersicht"

`mailcow-overview.json` wird von `build_dashboard.py` erzeugt (nicht von Hand bearbeiten):

```bash
python3 build_dashboard.py > mailcow-overview.json
```

Import in Grafana: *Dashboards → New → Import*. Die Datenquellen-UIDs (`PROM`, `INFLUX`) stehen oben im Skript.

Datenquellen:

* **Prometheus** – dieser Exporter (`mailcow_*`, inkl. MailFlow-Provider)
* **InfluxDB `icinga2`** – Icinga-Checks der Mail-VM (IMAP, SMTP, Submission, HTTP, CPU, RAM, Load, Disk)

Konventionen:

* Keine Daten → **UNKNOWN in Lila** (Stat-Kacheln per Mapping, Top-Listen per `keine Daten`-Fallback-Zeile).
* Quelle ok, aber Liste leer → `(keine)`.
* Status-Kacheln betrachten nur die letzten 5 Minuten.
* Antwortzeit-Schwellwerte liegen über dem gemessenen 7-Tage-P99 je Dienst; rot = Grenze für den Gesamtstatus.

Empfehlung für Icinga (`/etc/icinga2/features-enabled/influxdb.conf`): `enable_send_thresholds = true`
(Disk-Gesamtgröße → Disk in %) und `enable_send_metadata = true` (echter Check-Status statt nur Antwortzeit).
