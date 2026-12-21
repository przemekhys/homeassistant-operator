# Implementation Plan: Zgodność migracji oparta na możliwościach

**Branch**: `fix/migration-improvements` | **Date**: 2026-12-14 | **Spec**: [spec.md](spec.md)

**Input**: `specs/002-check-migration-compatibility/spec.md`

## Summary

Zastąpić exact-match numerów HA oceną obserwowanych możliwości, bezpiecznym porównaniem wersji i walidacją rzeczywistych bajtów archiwum. CLI pokazuje etapowe wyniki; operator i worker stosują własne świeże bramki przed efektami ubocznymi. Zachować bezpieczeństwo i odczyt istniejących dowodów. Pozytywne kontrole nie są gwarancją powodzenia przywrócenia; rzeczywiste restore pozostaje osobną weryfikacją.

## Technical Context

**Language/Version**: Go 1.27.0, toolchain 1.27.5.

**Primary Dependencies**: istniejące client-go/controller-runtime, Cobra, klient HA HTTP/WebSocket, istniejący walidator SecureTar v3 i gzip/TAR; bez nowej zależności wymaganej z góry.

**Storage**: istniejące CR migracji, trwałe immutable ConfigMap dowodów, Secrets i PVC; status jest projekcją, nie jedynym dowodem.

**Testing**: unit/fixture, mock HA, testy kontraktu CLI, envtest, bezpieczeństwo/restart/upgrade i pełne E2E rzeczywistego HA w izolowanym klastrze.

**Target Platform**: Kubernetes, Home Assistant Container, Linux amd64/arm64 CLI.

**Project Type**: eksperymentalny operator Kubernetes, CLI i workery.

**Performance Goals**: zachować dotychczasowe limity walidacji archiwum i timeouty; odczytowe kontrole bounded, bez wielokrotnego niepotrzebnego odszyfrowywania; brak wymogu nowego SLA.

**Constraints**: brak automatycznego retry niejednoznacznych operacji; bezpieczne redagowanie, RBAC i oddzielne zgody; profil oznacza rozpoznany format, nie gwarancję przyszłej zgodności HA; nieznane wymagane dowody blokują wykonanie, z wyjątkiem jednej zatwierdzonej próby przy niepotwierdzonej read-only dostępności samego polecenia tworzenia backupu.

**Scale/Scope**: wszystkie FR-001–FR-014; istniejący format outer TAR metadata v2 / SecureTar v3 / gzip-TAR, nie dowolne przyszłe formaty ani automatyczny cutover.

## Constitution Check

`.specify/memory/constitution.md` to niewypełniony szablon; nie zawiera zatwierdzonych zasad. Kontrola wiążących ADR:

| Bramka | Przed badaniem | Po projekcie |
|---|---|---|
| 0001: idempotencja, durable evidence, nieznany wynik | PASS warunkowy | PASS projektowo: osobny dispatch permit, brak retry POST po niepewności |
| 0003/0004: ownership, osobne zgody, RBAC i sekrety | PASS warunkowy | PASS projektowo: niezmienne referencje i zgody, brak ekspozycji treści |
| 0006/0008: walidacja i zgodność API | PASS warunkowy | PASS projektowo: zewnętrzne obserwacje poza admission, rozszerzenie eksperymentalne i test upgrade |
| 0011: spójność artefaktów | PASS warunkowy | PASS projektowo: generatory i walidacja CRD/Helm gdy zmienią się schematy |

Brak wyjątków. PASS projektowo nie oznacza uruchomienia testu ani dowodu kompatybilności przyszłych wydań. Poprzedni plan `specs/001-improve-migration-cli/plan.md` wymagał listy kwalifikowanych wersji; ta specyfikacja zastępuje tamtą decyzję w zakresie nowych migracji, nie osłabiając wymagań bezpieczeństwa ani dowodów istniejących migracji.

## Project Structure

### Documentation (this feature)

```text
specs/002-check-migration-compatibility/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── contracts/
│   └── compatibility.md
└── quickstart.md
```

### Source Code (repository root)

```text
cmd/migrate/                # scan, preflight, version i JSON
internal/migration/         # compatibility, backup, archive i restore
internal/migrationprotocol/ # powiązania requestów, zgód i dowodów
internal/controller/        # preflight, dispatch, obserwacja i restart
internal/haclient/          # read-only obserwacje HA
api/v1alpha1/ config/ charts/homeassistant-operator/ # API i instalacja
test/e2e/ hack/ docs/       # prawdziwa migracja i instrukcje
```

**Structure Decision**: Rozszerzyć istniejące moduły, bez nowego kontrolera i bez zastępowania obecnych granic bezpieczeństwa.

## Implementation sequence

1. Dodać testy aktualnych kontraktów i legacy descriptorów, porównań wersji, stanów `Unknown` i bezpieczeństwa one-shot; zachować istniejącą zgodność JSON.
2. Wprowadzić jawny, wersjonowany profil **formatu**, nie numeru HA; wiązać metadane archiwum z niezależnym źródłem i rozpoznać tylko istniejący pełny walidator. Zaprojektować ścieżkę historycznych profili bez przepisywania immutable ConfigMap.
3. Wprowadzić ograniczone, read-only obserwacje możliwości źródła i celu oraz politykę wersji z [research.md](research.md). Nie dowodzić operacji wysyłając testowe mutacje; brak obserwowalnego dowodu blokuje, poza wyraźnie oznaczoną i zatwierdzoną pojedynczą próbą dla niepotwierdzonego polecenia tworzenia backupu.
4. Udostępnić kontrole etapowe i remediation w CLI/statusie; dane przed powstaniem archiwum są `Unknown/Pending`, a nie `Pass`. Warunek gotowości obliczać wyłącznie dla danego etapu.
5. Zintegrować świeże kontrole w bezpośrednich ścieżkach operatora i workera przed backupem i restore; powiązać dowody i zgody z aktualnym requestem, kluczem, archiwum i tożsamościami; obsłużyć wyścig zmian oraz utratę obserwacji.
6. Zweryfikować stare i nowe requesty/dowody, zachowanie mieszanych wersji komponentów i upgrade, generowane artefakty i dokumentację; przeprowadzić rzeczywisty E2E dla dwóch obecnych wersji i dodatkowej wersji bez wpisu (SC-005).

### Nieznany wynik backupu

- **Odnalezienie istniejącego backupu**: użytkownik wskazuje ID, a system odczytuje dane i wymaga wiarygodnego trwałego powiązania z oryginalnym requestem; sama nazwa, czas, poprawne archiwum i wskazanie użytkownika nie są takim dowodem. Bez dowodu pozostaje `Unknown`, bez restore i bez ponownego dispatch.
- **Nowa próba**: po ostrzeżeniu o możliwych dwóch backupach, równoległej pracy, miejscu i retencji użytkownik podejmuje odrębną decyzję. Nowa tożsamość, zgoda, świeże kontrole i osobny trwały znacznik są obowiązkowe; stare dowody pozostają nienaruszone.
- **Bramka projektu T040**: przed implementacją T042/T044 zapisać macierz dowodów i wybrać nową operację albo wersjonowane rozszerzenie protokołu, uwzględniając bieżący limit jednego requestu na etap, konkurencję, restart i upgrade. Żadna z tych opcji nie jest jeszcze potwierdzoną implementacją.

## Operational questions

| Pytanie | Sygnał i ograniczenia |
|---|---|
| Dlaczego backup lub restore jest zablokowany? | Istniejące preflight checks/status `ID`, `Result`, `Reason`, `Remediation`; brak danych to `Unknown`. |
| Czy wynik odnosi się do obecnego zasobu i etapu? | Generacja i powiązane trwałe dowody; wynik CLI sam nie jest autoryzacją. |
| Czy efekt zewnętrzny jest nieznany? | Istniejące warunki `Unknown` oraz identyfikator dispatchu; brak automatycznego retry i logowania sekretów. |

## Complexity Tracking

Brak nieuzasadnionych naruszeń ADR. Nowy format dowodu uzasadniać wyłącznie potrzebą trwałego powiązania i upgrade; preferować istniejące struktury.
