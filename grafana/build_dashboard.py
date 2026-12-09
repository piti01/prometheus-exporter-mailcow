#!/usr/bin/env python3
"""Generates the Grafana dashboard "Mailcow – Übersicht" as JSON."""
import json
import sys

PROM = {"type": "prometheus", "uid": "bfcfia3l46gaob"}
INFLUX = {"type": "influxdb", "uid": "000000001"}
EXPR = {"type": "__expr__", "uid": "__expr__"}

N = 'instance="$node"'
H = '"hostname" =~ /^$icinga_host$/'

UNKNOWN_MAPPING = {
    "type": "special",
    "options": {"match": "null+nan", "result": {"text": "UNKNOWN", "color": "purple", "index": 0}},
}

_id = [0]


def nid():
    _id[0] += 1
    return _id[0]


def prom(expr, legend="", instant=True, ref="A", interval=None, hide=False):
    t = {"datasource": PROM, "refId": ref, "expr": expr, "legendFormat": legend or "__auto",
         "instant": instant, "range": not instant, "editorMode": "code"}
    if interval:
        t["interval"] = interval
    if hide:
        t["hide"] = True
    return t


def influx(query, ref="A", alias="", hide=False):
    t = {"datasource": INFLUX, "refId": ref, "query": query, "rawQuery": True, "resultFormat": "time_series"}
    if alias:
        t["alias"] = alias
    if hide:
        t["hide"] = True
    return t


def thresholds(*steps):
    """steps: (value or None, color)"""
    return {"mode": "absolute", "steps": [{"value": v, "color": c} for v, c in steps]}


NEUTRAL = thresholds((None, "blue"))


def stat(title, targets, grid, unit="none", th=NEUTRAL, mappings=None, color_mode="value",
         decimals=None, desc="", time_from=None, text_size=None, graph=False, reduce="lastNotNull"):
    p = {
        "id": nid(), "type": "stat", "title": title, "description": desc, "gridPos": grid,
        "datasource": targets[0]["datasource"] if len({json.dumps(t["datasource"]) for t in targets}) == 1 else {"type": "datasource", "uid": "-- Mixed --"},
        "targets": targets,
        "fieldConfig": {"defaults": {
            "unit": unit, "thresholds": th, "color": {"mode": "thresholds"},
            "mappings": [UNKNOWN_MAPPING] + (mappings or []), "noValue": "UNKNOWN",
        }, "overrides": []},
        "options": {
            "reduceOptions": {"calcs": [reduce], "fields": "", "values": False},
            "colorMode": color_mode, "graphMode": "area" if graph else "none",
            "justifyMode": "center", "textMode": "value", "wideLayout": True,
            "showPercentChange": False, "orientation": "auto",
        },
    }
    if decimals is not None:
        p["fieldConfig"]["defaults"]["decimals"] = decimals
    if time_from:
        p["timeFrom"] = time_from
        p["hideTimeOverride"] = True
    if text_size:
        p["options"]["text"] = {"valueSize": text_size}
    return p


def multi_stat(title, targets, grid, mappings, th, desc="", text_mode="value_and_name"):
    p = stat(title, targets, grid, th=th, mappings=mappings, color_mode="background", desc=desc)
    p["options"]["textMode"] = text_mode
    p["options"]["orientation"] = "vertical"
    p["options"]["justifyMode"] = "auto"
    p["options"]["text"] = {"titleSize": 12, "valueSize": 14}
    return p


def top_table(title, expr, label, health, name_col, val_col, th=NEUTRAL, desc="", grid=None):
    """Top list as table. Fallbacks: '(keine)' with 0 if the source is healthy but
    the list is empty, otherwise a NaN row that the UNKNOWN mapping shows in purple."""
    full = (f'{expr} or on() label_replace(0 * ({health}), "{label}", "(keine)", "", "") '
            f'or on() label_replace(vector(0) / 0, "{label}", "keine Daten", "", "")')
    return {
        "id": nid(), "type": "table", "title": title, "description": desc, "gridPos": grid, "datasource": PROM,
        "targets": [prom(full, legend="{{" + label + "}}")],
        "transformations": [
            {"id": "reduce", "options": {"reducers": ["last"], "mode": "seriesToRows", "includeTimeField": False}},
            {"id": "sortBy", "options": {"sort": [{"field": "Last", "desc": True}]}},
            {"id": "organize", "options": {"renameByName": {"Field": name_col, "Last": val_col}}},
        ],
        "fieldConfig": {"defaults": {
            "unit": "none", "decimals": 0, "min": 0, "thresholds": th, "color": {"mode": "thresholds"},
            "mappings": [UNKNOWN_MAPPING], "noValue": "UNKNOWN", "custom": {"align": "auto", "cellOptions": {"type": "auto"}},
        }, "overrides": [{"matcher": {"id": "byName", "options": val_col}, "properties": [
            {"id": "custom.cellOptions", "value": {"type": "gauge", "mode": "basic", "valueDisplayMode": "color"}},
            {"id": "custom.width", "value": 120}]}]},
        "options": {"showHeader": True, "cellHeight": "sm", "footer": {"show": False, "reducer": ["sum"], "fields": ""}},
    }


def healthy(expr):
    """Series exists (value 1) only if the data source works."""
    return f"({expr}) == 1"


def timeseries(title, targets, grid, unit="none", desc="", stack=False, bars=False, overrides=None,
               min0=True, interval=None, decimals=None):
    custom = {
        "drawStyle": "bars" if bars else "line", "lineWidth": 2, "fillOpacity": 70 if bars else 8,
        "gradientMode": "none", "showPoints": "never", "spanNulls": False,
        "stacking": {"mode": "normal" if stack else "none", "group": "A"},
        "axisBorderShow": False, "barAlignment": 0, "lineInterpolation": "linear",
    }
    defaults = {"unit": unit, "custom": custom, "color": {"mode": "palette-classic"}}
    if min0:
        defaults["min"] = 0
    if decimals is not None:
        defaults["decimals"] = decimals
    p = {
        "id": nid(), "type": "timeseries", "title": title, "description": desc, "gridPos": grid,
        "datasource": targets[0]["datasource"], "targets": targets,
        "fieldConfig": {"defaults": defaults, "overrides": overrides or []},
        "options": {
            "legend": {"showLegend": True, "displayMode": "table", "placement": "right", "calcs": ["lastNotNull", "max"]},
            "tooltip": {"mode": "multi", "sort": "desc"},
        },
    }
    if interval:
        p["interval"] = interval
    return p


def row(title, y, collapsed=False, panels=None):
    return {"id": nid(), "type": "row", "title": title, "collapsed": collapsed,
            "gridPos": {"h": 1, "w": 24, "x": 0, "y": y}, "panels": panels or []}


def g(x, y, w, h):
    return {"x": x, "y": y, "w": w, "h": h}


def color_override(name, color):
    return {"matcher": {"id": "byName", "options": name},
            "properties": [{"id": "color", "value": {"mode": "fixed", "fixedColor": color}}]}


UPDOWN = [{"type": "value", "options": {"0": {"text": "DOWN", "color": "red", "index": 1},
                                         "1": {"text": "UP", "color": "green", "index": 2}}}]

# Cumulative rspamd values are exported as gauges: `> 0` drops the 0-samples an
# older exporter emitted on API errors (they look like counter resets), `+ 0`
# drops the metric name so Prometheus does not add a "not a counter" notice.

# Response time thresholds (seconds), set above the measured 7-day P99 of each check
# (IMAP p99 0.026 s, SMTP p99 3.5 s because of the postscreen greeting delay,
# submission p99 0.22 s, web p99 0.06 s). Red = the limit used for the overall status.
RT_IMAP = (0.25, 1)
RT_SMTP = (4, 8)
RT_SUB = (1, 3)
RT_WEB = (0.5, 2)


def rt_th(limits):
    return thresholds((None, "green"), (limits[0], "orange"), (limits[1], "red"))


def influx_last(measurement, service=None, service_re=None, metric="time"):
    cond = [H, f'"metric" = \'{metric}\'']
    if service:
        cond.append(f'"service" = \'{service}\'')
    if service_re:
        cond.append(f'"service" =~ /{service_re}/')
    return f'SELECT last("value") FROM "{measurement}" WHERE {" AND ".join(cond)} AND $timeFilter'


panels = []
y = 0

# ---------------------------------------------------------------- Status
panels.append(row("Status jetzt", y)); y += 1

# Hidden Influx queries share the alias "ok" so the server-side expressions can
# join them (different series names would not match), and each is reduced to a
# single number first (the checks run at different seconds).
overall_targets = [
    prom(f'max(up{{job="mailcow",{N}}})', ref="A", hide=True),
    prom(f'min(mailcow_container_running{{{N}}})', ref="B", hide=True),
    influx(influx_last("imap"), ref="C", alias="ok", hide=True),
    influx(influx_last("smtp", service="smtp"), ref="D", alias="ok", hide=True),
    influx(influx_last("smtp_auth"), ref="E", alias="ok", hide=True),
    influx(influx_last("http", service="mailcowUI_Reachability_IPv4"), ref="F", alias="ok", hide=True),
] + [
    {"datasource": EXPR, "refId": "R" + r, "type": "reduce", "expression": r, "reducer": "last",
     "settings": {"mode": "dropNN"}, "hide": True}
    for r in "CDEF"
] + [
    {"datasource": EXPR, "refId": "STATUS", "type": "math",
     "expression": f"($A == 1) * ($B == 1) * ($RC < {RT_IMAP[1]}) * ($RD < {RT_SMTP[1]}) * ($RE < {RT_SUB[1]}) * ($RF < {RT_WEB[1]})"},
]
p = stat("Gesamtstatus", overall_targets, g(0, y, 6, 8), th=thresholds((None, "red"), (1, "green")),
         mappings=[{"type": "value", "options": {"0": {"text": "STÖRUNG", "color": "red", "index": 1},
                                                  "1": {"text": "ALLES OK", "color": "green", "index": 2}}}],
         color_mode="background", time_from="5m", text_size=40,
         desc=f"ALLES OK, wenn der Exporter erreichbar ist, alle Container laufen und IMAP (<{RT_IMAP[1]} s), "
              f"SMTP (<{RT_SMTP[1]} s), Submission (<{RT_SUB[1]} s) und die mailcow-Weboberfläche (<{RT_WEB[1]} s) "
              "in den letzten 5 Minuten geantwortet haben. UNKNOWN: mindestens eine Quelle liefert keine Daten.")
panels.append(p)

tiles1 = [
    ("Exporter", [prom(f'max(up{{job="mailcow",{N}}})')], "none", thresholds((None, "red"), (1, "green")), UPDOWN, None,
     "Prometheus erreicht den mailcow-Exporter."),
    ("Container", [prom(f'sum(1 - mailcow_container_running{{{N}}})')], "suffix: gestoppt",
     thresholds((None, "green"), (1, "red")), [{"type": "value", "options": {"0": {"text": "alle laufen", "color": "green", "index": 3}}}], None,
     "Anzahl gestoppter mailcow-Container (Details in der Zeile 'Container' unten)."),
    ("Mail-Queue", [prom(f'sum(mailcow_mailq{{{N}}}) or on() (0 * ({healthy(f"max(mailcow_exporter_success{{{N},provider=\"provider.Mailq\"}})")}))')], "none",
     thresholds((None, "green"), (10, "orange"), (50, "red")), None, None,
     "Mails in der Postfix-Queue (deferred, hold, ...). 0 = leer."),
    ("IMAP", [influx(influx_last("imap"))], "s", rt_th(RT_IMAP), None, "5m",
     f"Antwortzeit des IMAP-Checks (Icinga). Normal ~0,02 s; orange ab {RT_IMAP[0]} s, rot ab {RT_IMAP[1]} s."),
    ("SMTP (25)", [influx(influx_last("smtp", service="smtp"))], "s", rt_th(RT_SMTP), None, "5m",
     f"Antwortzeit des SMTP-Checks (Icinga). Schwankt wegen der postscreen-Begrüßungsverzögerung (P99 ~3,5 s); orange ab {RT_SMTP[0]} s, rot ab {RT_SMTP[1]} s."),
    ("Submission", [influx(influx_last("smtp_auth"))], "s", rt_th(RT_SUB), None, "5m",
     f"Antwortzeit des SMTP-AUTH-Checks (Icinga). Normal ~0,03 s; orange ab {RT_SUB[0]} s, rot ab {RT_SUB[1]} s."),
]
for i, (title, tg, unit, th, mp, tf, desc) in enumerate(tiles1):
    panels.append(stat(title, tg, g(6 + i * 3, y, 3, 4), unit=unit, th=th, mappings=mp, color_mode="background",
                       time_from=tf, desc=desc))

tiles2 = [
    ("Web-UI IPv4", "mailcowUI_Reachability_IPv4"),
    ("Web-UI IPv6", "mailcowUI_Reachability_IPv6"),
    ("SOGo IPv4", "SOGo_Reachability_IPv4"),
    ("SOGo IPv6", "SOGo_Reachability_IPv6"),
]
for i, (title, svc) in enumerate(tiles2):
    panels.append(stat(title, [influx(influx_last("http", service=svc))], g(6 + i * 3, y + 4, 3, 4), unit="s",
                       th=rt_th(RT_WEB), color_mode="background", time_from="5m",
                       desc=f"HTTP-Antwortzeit ({svc}, Icinga). Normal ~0,05 s; orange ab {RT_WEB[0]} s, rot ab {RT_WEB[1]} s."))
panels.append(stat("MailFlow", [prom(f'min(mailcow_mailflow_poll_success{{{N}}})')], g(18, y + 4, 3, 4),
                   th=thresholds((None, "red"), (1, "green")),
                   mappings=[{"type": "value", "options": {"0": {"text": "FEHLER", "color": "red", "index": 1},
                                                            "1": {"text": "OK", "color": "green", "index": 2}}}],
                   color_mode="background",
                   desc="Liest der Exporter (MailFlow-Provider) Postfix-Log, Rspamd-History und Ratelimit-Log? UNKNOWN, solange der erweiterte Exporter nicht ausgerollt ist."))
panels.append(stat("Uptime (min.)", [prom(f'time() - max(mailcow_container_start{{{N}}})')], g(21, y + 4, 3, 4),
                   unit="s", th=thresholds((None, "orange"), (3600, "green")), color_mode="background", decimals=0,
                   desc="Laufzeit des zuletzt (neu) gestarteten mailcow-Containers. Orange: Neustart in der letzten Stunde."))
y += 8

panels.append(timeseries("Antwortzeiten", [
    influx(f'SELECT mean("value") FROM "imap" WHERE {H} AND "metric" = \'time\' AND $timeFilter GROUP BY time($__interval) fill(null)', ref="A", alias="IMAP"),
    influx(f'SELECT mean("value") FROM "smtp" WHERE {H} AND "service" = \'smtp\' AND "metric" = \'time\' AND $timeFilter GROUP BY time($__interval) fill(null)', ref="B", alias="SMTP"),
    influx(f'SELECT mean("value") FROM "smtp_auth" WHERE {H} AND "metric" = \'time\' AND $timeFilter GROUP BY time($__interval) fill(null)', ref="C", alias="Submission"),
    influx(f'SELECT mean("value") FROM "http" WHERE {H} AND "metric" = \'time\' AND $timeFilter GROUP BY time($__interval), "service" fill(null)', ref="D", alias="$tag_service"),
], g(0, y, 24, 7), unit="s", desc="Antwortzeiten der Icinga-Checks gegen den Mailserver."))
y += 7

# ---------------------------------------------------------------- Nutzung
panels.append(row("Nutzung – letzte 3 Tage", y)); y += 1
W = '{N},direction="{d}",status="{s}"'
usage = [
    ("Ausgang zugestellt", f'sum(mailcow_mailflow_window_deliveries{{{N},direction="outbound",status="sent"}})', NEUTRAL, "Zustellungen an externe Server (status=sent), pro Empfänger."),
    ("Eingang zugestellt", f'sum(mailcow_mailflow_window_deliveries{{{N},direction="inbound",status="sent"}})', NEUTRAL, "Zustellungen in lokale Postfächer (LMTP, status=sent), pro Empfänger."),
    ("Bounces", f'sum(mailcow_mailflow_window_deliveries{{{N},status="bounced"}})', thresholds((None, "green"), (20, "orange"), (100, "red")), "Endgültig abgewiesene Zustellungen."),
    ("Zurückgestellt", f'sum(mailcow_mailflow_window_deliveries{{{N},status="deferred"}})', thresholds((None, "green"), (50, "orange"), (500, "red")), "Zustellversuche mit status=deferred (jeder Versuch zählt)."),
    ("Von Rspamd geprüft", f'sum(increase(((mailcow_rspamd_scanned{{{N}}} > 0) + 0)[3d:1m]))', NEUTRAL, "Alle von Rspamd gescannten Mails (ein- und ausgehend), letzte 3 Tage."),
    ("Datenabdeckung", f'100 * min(mailcow_mailflow_coverage_seconds{{{N},source=~"postfix|rspamd"}}) / max(mailcow_mailflow_window_seconds{{{N}}})',
     thresholds((None, "red"), (50, "orange"), (99, "green")),
     "Wie viel der 3 Tage tatsächlich erfasst ist. Unter 100 %: Der Exporter läuft noch nicht lange genug, die Werte links sind dann zu niedrig."),
]
for i, (title, expr, th, desc) in enumerate(usage):
    panels.append(stat(title, [prom(expr)], g(i * 4, y, 4, 4), unit="percent" if title == "Datenabdeckung" else "none",
                       th=th, decimals=0, desc=desc))
y += 4
panels.append(timeseries("Mails pro Stunde", [
    prom(f'sum by (direction) (increase(mailcow_mailflow_deliveries_total{{{N},status="sent"}}[1h]))', legend="zugestellt {{direction}}", instant=False, ref="A"),
    prom(f'sum(increase(((mailcow_rspamd_scanned{{{N}}} > 0) + 0)[1h:1m]))', legend="von Rspamd geprüft", instant=False, ref="B"),
], g(0, y, 24, 7), interval="5m", decimals=0,
    desc="Zustellungen pro Stunde (MailFlow) und Rspamd-Scans pro Stunde."))
y += 7
tops = [
    ("Top 5 Absender ausgehend (Konten)", "mailcow_mailflow_top_senders", "outbound", "sender"),
    ("Top 5 Empfänger ausgehend", "mailcow_mailflow_top_recipients", "outbound", "recipient"),
    ("Top 5 Absender eingehend", "mailcow_mailflow_top_senders", "inbound", "sender"),
    ("Top 5 Empfänger eingehend", "mailcow_mailflow_top_recipients", "inbound", "recipient"),
]
for i, (title, metric, d, label) in enumerate(tops):
    panels.append(top_table(title, f'sort_desc({metric}{{{N},direction="{d}"}})', label,
                            healthy(f'max(mailcow_mailflow_poll_success{{{N},source="rspamd"}})'),
                            "Absender" if label == "sender" else "Empfänger", "Mails",
                            desc="Mails in den letzten 3 Tagen (Rspamd-History). Ausgehend = authentifizierter Benutzer.",
                            grid=g(i * 6, y, 6, 7)))
y += 7

# ---------------------------------------------------------------- Sicherheit
panels.append(row("Sicherheit & ungewöhnliche Nutzung – letzte 3 Tage", y)); y += 1
sec = [
    ("Spam im Ausgang", f'sum(mailcow_mailflow_window_scanned{{{N},direction="outbound",action=~"reject|soft reject|add header|rewrite subject"}})',
     thresholds((None, "green"), (1, "orange"), (10, "red")), "Mails authentifizierter Benutzer, die Rspamd als Spam bewertet hat – typisches Zeichen für ein kompromittiertes Konto."),
    ("Login-Fehlversuche", f'sum(mailcow_mailflow_window_sasl_auth_failures{{{N}}})',
     thresholds((None, "green"), (100, "orange"), (1000, "red")), "Fehlgeschlagene SMTP-Logins (Brute-Force-Indikator)."),
    ("Ratelimit-Treffer", f'sum(mailcow_mailflow_window_ratelimited{{{N}}})',
     thresholds((None, "green"), (1, "orange"), (50, "red")), "Mails, die an ein mailcow-Ratelimit gestoßen sind."),
    ("SMTP-Rejects", f'sum(mailcow_mailflow_window_smtp_rejects{{{N}}})', NEUTRAL, "Von Postfix abgewiesene Verbindungen/Empfänger."),
    ("Log-Lücken", f'sum(increase(mailcow_mailflow_log_gaps_total{{{N}}}[3d]))',
     thresholds((None, "green"), (1, "orange")), "Polls, bei denen Log-Einträge vermutlich verloren gingen. >0: Poll-Intervall senken oder LOG_LINES erhöhen."),
    ("Quarantäne", f'sum(mailcow_quarantine_count{{{N}}}) or on() (0 * ({healthy(f"max(mailcow_exporter_success{{{N},provider=\"provider.Quarantine\"}})")}))', NEUTRAL, "Mails aktuell in Quarantäne."),
]
for i, (title, expr, th, desc) in enumerate(sec):
    panels.append(stat(title, [prom(expr)], g(i * 4, y, 4, 4), th=th, decimals=0, desc=desc))
y += 4
POSTFIX_OK = healthy(f'max(mailcow_mailflow_poll_success{{{N},source="postfix"}})')
sec_tables = [
    ("Konten mit den meisten Login-IPs", f'sort_desc(mailcow_mailflow_top_sasl_users_unique_ips{{{N}}})', "user", POSTFIX_OK,
     "Konto", "IPs", thresholds((None, "green"), (5, "orange"), (10, "red")),
     "Verschiedene Client-IPs pro Konto bei SMTP-AUTH. Viele IPs = mögliches gekapertes Konto (IPs werden nicht gespeichert)."),
    ("Meiste SMTP-Logins", f'sort_desc(mailcow_mailflow_top_sasl_users{{{N}}})', "user", POSTFIX_OK,
     "Konto", "Logins", NEUTRAL, "Authentifizierte SMTP-Sitzungen pro Konto."),
    ("Ratelimit je Konto", f'sort_desc(mailcow_mailflow_top_ratelimited{{{N}}})', "user",
     healthy(f'max(mailcow_mailflow_poll_success{{{N},source="ratelimit"}})'),
     "Konto", "Treffer", thresholds((None, "orange")), "Konten/Absender, die am häufigsten ins Ratelimit laufen."),
    ("Queue (deferred) nach Absender", f'sort_desc(sum by (sender) (mailcow_mailq{{{N},queue="deferred"}}))', "sender",
     healthy(f'max(mailcow_exporter_success{{{N},provider="provider.Mailq"}})'),
     "Absender", "Mails", thresholds((None, "green"), (1, "orange"), (20, "red")), "Aktuell zurückgestellte Mails nach Absender."),
]
for i, (title, expr, label, health, name_col, val_col, th, desc) in enumerate(sec_tables):
    panels.append(top_table(title, expr, label, health, name_col, val_col, th=th, desc=desc, grid=g(i * 6, y, 6, 7)))
y += 7

# ---------------------------------------------------------------- Rspamd
panels.append(row("Rspamd – letzte 3 Tage", y)); y += 1
ACTION_COLORS = {"no action": "green", "greylist": "yellow", "add header": "orange",
                 "rewrite subject": "light-orange", "soft reject": "light-red", "reject": "red"}
rsp = [
    ("Durchgelassen", "no action", "Mails ohne Beanstandung."),
    ("Greylisting", "greylist", "Vorläufig abgewiesen (Greylisting)."),
    ("Als Spam markiert", "add header", "Zugestellt, aber als Spam markiert (Junk)."),
    ("Abgelehnt", "reject", "Von Rspamd abgelehnt."),
]
for i, (title, action, desc) in enumerate(rsp):
    panels.append(stat(title, [prom(f'sum(increase(((mailcow_rspamd_action{{{N},action="{action}"}} > 0) + 0)[3d:1m]))')],
                       g(i * 4, y, 4, 4), th=thresholds((None, ACTION_COLORS[action])), decimals=0, desc=desc))
panels.append(stat("Ablehnungsquote", [prom(
    f'100 * sum(increase(((mailcow_rspamd_action{{{N},action=~"reject|soft reject"}} > 0) + 0)[3d:1m])) / sum(increase(((mailcow_rspamd_scanned{{{N}}} > 0) + 0)[3d:1m]))')],
    g(16, y, 4, 4), unit="percent", decimals=1, th=NEUTRAL, desc="Anteil abgelehnter an allen gescannten Mails."))
panels.append(stat("Spamquote Ausgang", [prom(
    f'100 * sum(mailcow_mailflow_window_scanned{{{N},direction="outbound",action!="no action"}}) / sum(mailcow_mailflow_window_scanned{{{N},direction="outbound"}})')],
    g(20, y, 4, 4), unit="percent", decimals=1, th=thresholds((None, "green"), (1, "orange"), (5, "red")),
    desc="Anteil ausgehender Mails, die Rspamd nicht als sauber bewertet hat."))
y += 4
panels.append(timeseries("Rspamd-Actions pro Stunde", [
    prom(f'sum by (action) (increase(((mailcow_rspamd_action{{{N}}} > 0) + 0)[1h:1m]))', legend="{{action}}", instant=False)],
    g(0, y, 16, 8), stack=True, bars=True, interval="1h", decimals=0,
    overrides=[color_override(a, c) for a, c in ACTION_COLORS.items()],
    desc="Rspamd-Entscheidungen pro Stunde (gestapelt)."))
panels.append(top_table("Ausgehend nach Action", f'sort_desc(mailcow_mailflow_window_scanned{{{N},direction="outbound"}})', "action",
                        healthy(f'max(mailcow_mailflow_poll_success{{{N},source="rspamd"}})'), "Action", "Mails",
                        desc="Rspamd-Bewertung ausgehender Mails (authentifizierte Benutzer), letzte 3 Tage.", grid=g(16, y, 8, 8)))
y += 8

# ---------------------------------------------------------------- System
panels.append(row("System – Mail-VM", y)); y += 1
sysstats = [
    ("CPU-Auslastung", f'SELECT 100 - last("value") FROM "cpu" WHERE {H} AND "metric" = \'idle_time\' AND $timeFilter', "percent",
     thresholds((None, "green"), (70, "orange"), (90, "red")), "100 % minus Idle (Icinga)."),
    ("RAM belegt", f'SELECT 100 - last("value") FROM "linux_memory" WHERE {H} AND "metric" = \'Free\' AND $timeFilter', "percent",
     thresholds((None, "green"), (80, "orange"), (90, "red")), "100 % minus freier Speicher laut check_linux_memory (Icinga)."),
    ("Load pro Kern (5 min)", f'SELECT last("value") FROM "load" WHERE {H} AND "metric" = \'scaled_load5\' AND $timeFilter', "none",
     thresholds((None, "green"), (1, "orange"), (2, "red")), "Load-Average geteilt durch Anzahl CPU-Kerne."),
    ("Disk / belegt", f'SELECT last("value") FROM "disk" WHERE {H} AND "metric" = \'/\' AND $timeFilter', "bytes",
     NEUTRAL, "Belegter Platz auf /. Für eine %-Anzeige braucht Icinga 'enable_send_thresholds = true' im InfluxdbWriter (dann wird die Gesamtgröße mitgeschrieben)."),
]
for i, (title, q, unit, th, desc) in enumerate(sysstats):
    panels.append(stat(title, [influx(q)], g(i * 4, y, 4, 4), unit=unit, th=th,
                       color_mode="value" if th is NEUTRAL else "background",
                       time_from="5m", decimals=2 if title.startswith("Load") else 1, desc=desc))
panels.append(stat("Disk-Wachstum 7 Tage", [influx(
    f'SELECT last("value") - first("value") FROM "disk" WHERE {H} AND "metric" = \'/\' AND $timeFilter')],
    g(16, y, 4, 4), unit="bytes", time_from="7d", decimals=1, th=NEUTRAL, desc="Zunahme des belegten Platzes auf / in 7 Tagen."))
panels.append(stat("Postfächer belegt", [prom(f'sum(mailcow_mailbox_quota_used{{{N}}})')],
                   g(20, y, 4, 4), unit="bytes", decimals=1, th=NEUTRAL, desc="Summe der Postfachgrößen (mailcow)."))
y += 4
panels.append(timeseries("CPU & RAM", [
    influx(f'SELECT 100 - mean("value") FROM "cpu" WHERE {H} AND "metric" = \'idle_time\' AND $timeFilter GROUP BY time($__interval) fill(null)', ref="A", alias="CPU"),
    influx(f'SELECT 100 - mean("value") FROM "linux_memory" WHERE {H} AND "metric" = \'Free\' AND $timeFilter GROUP BY time($__interval) fill(null)', ref="B", alias="RAM"),
], g(0, y, 8, 7), unit="percent", desc="CPU- und RAM-Auslastung in Prozent."))
panels[-1]["fieldConfig"]["defaults"]["max"] = 100
panels.append(timeseries("Load pro Kern", [
    influx(f'SELECT mean("value") FROM "load" WHERE {H} AND "metric" =~ /^scaled_load(1|5|15)$/ AND $timeFilter GROUP BY time($__interval), "metric" fill(null)', alias="$tag_metric"),
], g(8, y, 8, 7), desc="Load-Average pro CPU-Kern."))
panels.append(timeseries("Disk / belegt", [
    influx(f'SELECT mean("value") FROM "disk" WHERE {H} AND "metric" = \'/\' AND $timeFilter GROUP BY time($__interval) fill(null)', alias="/"),
], g(16, y, 8, 7), unit="bytes", min0=False, desc="Belegter Platz auf /."))
y += 7

# ---------------------------------------------------------------- Container (collapsed)
cont = multi_stat("Container", [prom(f'mailcow_container_running{{{N}}}', legend="{{container}}")], g(0, y + 1, 24, 6),
                  mappings=UPDOWN, th=thresholds((None, "red"), (1, "green")), desc="Status aller mailcow-Container.")
panels.append(row("Container", y, collapsed=True, panels=[cont])); y += 1

dashboard = {
    "uid": "mailcow-overview",
    "title": "Mailcow – Übersicht",
    "tags": ["mailcow", "mail"],
    "timezone": "browser",
    "schemaVersion": 41,
    "editable": True,
    "graphTooltip": 1,
    "refresh": "1m",
    "time": {"from": "now-24h", "to": "now"},
    "description": "Status, Nutzung, Rspamd und System des Mailservers. UNKNOWN (lila) = keine Daten von der Quelle.",
    "templating": {"list": [
        {"name": "node", "label": "Mailcow (Prometheus)", "type": "query", "datasource": PROM,
         "query": {"qryType": 1, "query": "label_values(mailcow_api_success,instance)", "refId": "PrometheusVariableQueryEditor-VariableQuery"},
         "definition": "label_values(mailcow_api_success,instance)", "refresh": 1, "includeAll": False, "multi": False,
         "current": {"text": "mail.gammahost.de:443", "value": "mail.gammahost.de:443"}, "sort": 1},
        {"name": "icinga_host", "label": "Host (Icinga)", "type": "query", "datasource": INFLUX,
         "query": 'SHOW TAG VALUES FROM "imap" WITH KEY = "hostname"', "definition": 'SHOW TAG VALUES FROM "imap" WITH KEY = "hostname"',
         "refresh": 1, "includeAll": False, "multi": False,
         "current": {"text": "mail.srv.gammahost.net", "value": "mail.srv.gammahost.net"}, "sort": 1},
    ]},
    "annotations": {"list": []},
    "links": [{"title": "Mailcow (alt)", "type": "link", "url": "/grafana/d/aEtQVV4Va/mailcow", "icon": "dashboard"}],
    "panels": panels,
}

json.dump(dashboard, sys.stdout, ensure_ascii=False, indent=1)
