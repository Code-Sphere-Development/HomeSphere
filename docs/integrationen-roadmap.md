# Geplante Integrationen

Stand 2026-11-24. Collins Liste der Integrationen, die HomeSphere künftig bekommen soll.

- **Umsetzung:** Jede wird ein eigenes Plugin-Repo `HSP-<Name>` in `Code-Sphere-Development`. Sie wird nicht fest eingebaut, sondern über den Marktplatz installiert und aktualisiert.
- **Reihenfolge:** Noch offen.
- **Hinweise in der Tabelle:** Das sind erste Einschätzungen und keine Festlegung.

| Integration | Repo (Vorschlag) | Anbindung (erste Einschätzung) |
|---|---|---|
| Alexa Devices | `HSP-Alexa-Devices` | Amazon-Cloud, keine offizielle lokale Schnittstelle |
| Apple TV | `HSP-Apple-TV` | lokal im Netz (Companion-/AirPlay-Protokoll), Kopplung per PIN |
| Bambu Lab | `HSP-Bambu-Lab` | lokal per MQTT des Druckers (LAN-Modus) oder Bambu-Cloud |
| Dreame Vacuum | `HSP-Dreame-Vacuum` | Hersteller-Cloud, teils lokal (miIO) |
| ESPHome | `HSP-ESPHome` | lokal, native ESPHome-API |
| FRITZ!Box Smart Home | `HSP-FRITZBox-SmartHome` | lokal, AVM AHA-HTTP-Schnittstelle (DECT-Thermostate, Steckdosen) |
| FRITZ!Box Tools | `HSP-FRITZBox-Tools` | lokal, TR-064 (Anwesenheit, WLAN, Internetstatus) |
| NINA | `HSP-NINA` | öffentliche Warn-Schnittstelle des BBK, kein Konto nötig |
| OneDrive | `HSP-OneDrive` | Microsoft Graph, z. B. als Ziel für Sicherungen |
| Petlibro | `HSP-Petlibro` | Hersteller-Cloud |
| Pi-hole | `HSP-Pi-hole` | lokal, Pi-hole-API |
| PlayStation Network | `HSP-PlayStation-Network` | Sony-Cloud (Online-Status, Spiel) |
| Ring | `HSP-Ring` | Ring-Cloud, Kameras und Klingel (Zwei-Faktor-Anmeldung) |
| Spotify | `HSP-Spotify` | Spotify Web API (Wiedergabe steuern) |
| TP-Link Smart Home | `HSP-TP-Link` | lokal (Kasa/Tapo-Protokolle) |
| Tuya | `HSP-Tuya` | Tuya-Cloud, teils lokal |
| UptimeSphere | `HSP-UptimeSphere` | eigene API; die bestehende HA-Integration `UptimeSphere-HomeAssistant` dient als Vorlage |
| Wake on LAN | `HSP-Wake-on-LAN` | lokal, Magic Packet (braucht Broadcast im Heimnetz) |
| WiZ | `HSP-WiZ` | lokal per UDP |

## Grundsätze für alle

- **Zugangsdaten:** Sie liegen nur im Geheimnisspeicher der Plattform (verschlüsselt) und nie in Dateien oder Logs.
- **Lokal vor Cloud:** Wo es beides gibt, bevorzugt die Integration den lokalen Weg.
- **Cloud-Anbindungen:** Integrationen mit Cloud-Anbindung zeigen klar, wenn die Cloud nicht erreichbar ist (Zustand „nicht verfügbar“ mit Grund).
- **Geräte hinzufügen:** Jede Integration bringt einen Eintrag für „Gerät hinzufügen“ mit.
