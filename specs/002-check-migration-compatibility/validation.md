# Wyniki lokalnej walidacji

Data: 2026-12-23. Poniższe wyniki lokalne dotyczą commita `161ba04` przed
integracją z nowszym `dev`; nie stanowią dowodu rzeczywistego restore ani
zgodności dowolnych wersji Home Assistant na zintegrowanej gałęzi.

| Kontrola | Wynik |
|---|---|
| `make manifests generate`, `make helm-sync`, `make docs-api` | PASS; ponowna synchronizacja nie zmieniła sum kontrolnych CRD, deepcopy ani referencji API. |
| `make helm-verify` | PASS; zgodność z `config/`, ekwiwalencja renderów, RBAC względem v1.8.0, polityki sieciowe oraz 56 testów chartu. |
| `make test` | PASS po poprawieniu testowych fixture’ów zgody i UID. Pierwszy przebieg wykrył dwa błędne fixture’y; nie był PASS. |
| `make lint` | PASS; `0 issues`. |
| Lokalne polecenia Go z quickstartu z bezwzględnym `KUBEBUILDER_ASSETS` | PASS; wersja envtest Kubernetes 1.37.0. |
| Lokalna `TestMigrationVersionScenarioMatrix` | PASS dla 2026.11.0, 2026.12.2 i 2026.10.4 jako danych wejściowych polityki, bez uruchamiania HA. |
| Klastrowy recovery z T045 | PASS na wydzielonym k3d dla CLI, binarium workera, obiektów Kubernetes i mocka HA przez HTTP/WebSocket. Nie uruchomiono managera produkcyjnego, workera w Podzie ani rzeczywistego HA. |
| Rzeczywista migracja trzech wersji, w tym backup, upload, restore i dane | Nie wykonano w tej walidacji; osobne zadanie T037. |
| Starsze CLI i bieżący manager, restart oraz klastrowa podmiana dowodu | Scenariusze dodane; nie wykonano z wcześniejszym binarium i rzeczywistym HA. Test lokalny potwierdza, że symulowana podmiana nie zmienia zapisanego obiektu. |

`helm` i plugin `unittest` 1.3.0 były dostępne. Analyzer pomocniczy zgłosił
heurystyczne uwagi do istniejącego chartu: rozpoznaje między innymi nazwy
kontenerów jako nazwy zasobów, ustawienia bezpieczeństwa przekazywane z
`values.yaml` jako brak ustawień oraz ścieżkę tokenu w `bearerTokenFile` jako
potencjalny sekret. Nie są to wyniki `make helm-verify` ani dowód audytu
bezpieczeństwa; pełny audyt pozostaje w T038.

## T037: przebiegi rzeczywiste

Poniższe wyniki dotyczą commita `161ba04` przed integracją z nowszym `dev`.
Po integracji zmienił się sposób odczytu profilu źródła przez workera;
pełnych przebiegów E2E na zintegrowanej wersji jeszcze nie powtórzono.

- 2026.11.0: pierwszy kompletny przebieg osiągnął `BackupReady`, ale nie
  ukończył restore z powodu braku `get` do docelowego HomeAssistant w roli
  testowego workera. Operacja zakończyła się `Unknown`; nie została ponowiona.
  Po poprawce RBAC osobny nowy klaster przeszedł cały
  `test-e2e-migration-cli` w 307,5 s, włącznie z weryfikacją danych.
- 2026.12.2: pełny `test-e2e-migration-cli` przeszedł na osobnym klastrze;
  wykonanie testu trwało 303,0 s.
- 2026.10.4: pełny `test-e2e-migration-cli` przeszedł na osobnym klastrze;
  wykonanie testu trwało 302,7 s. Była to stabilna wersja niewymieniona
  w historycznej tabeli.
