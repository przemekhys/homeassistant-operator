---
description: "Zadania zgodności migracji opartej na możliwościach"
---

# Tasks: Zgodność migracji oparta na możliwościach

**Input**: `specs/002-check-migration-compatibility/plan.md`, `spec.md`, `research.md`, `data-model.md`, `contracts/compatibility.md`, `quickstart.md`.

**Tests**: Specyfikacja wymaga testów; dla nowych zachowań najpierw przygotuj testy wykazujące brak implementacji. `[P]` oznacza niezależne pliki i brak nieukończonych zależności w danej grupie. Ścieżki są względem repozytorium.

## Phase 1: Setup

**Purpose**: Ustalić bezpieczną bazę pracy i walidacji.

- [x] T001 Sprawdź branch, istniejące zmiany, dostępność Go/envtest/Helm oraz skutki celów `test`, `manifests`, `helm-sync` i `test-e2e-migration-cli` w `Makefile`; nie nadpisuj cudzych zmian.
- [x] T002 Przeczytaj `hack/migration-cli-e2e.sh` i `hack/migration-cli-e2e-fixture.sh`; ustal nazwy, zakres tworzenia i usuwania jednorazowego klastra oraz dostępność trzech testowych obrazów HA bez używania klastra produkcyjnego.

## Phase 2: Foundational

**Purpose**: Ustalić wspólną politykę wersji i niezmienniki, potrzebne każdemu scenariuszowi.

- [x] T003 Dodaj w `internal/migration/compatibility_test.go` testy porównania stabilnych wersji źródła i celu, wersji wcześniej niewymienionych, downgrade, braków, `latest`, custom i prerelease; wymaganie: „Przyjąć normalizowaną stabilną wersję `YYYY.M.P`; prerelease, nieparsowalne i nieporównywalne wartości blokują operację w tej iteracji.”
- [x] T004 Wprowadź w `internal/migration/compatibility.go` parser i porównanie bez tabeli dokładnych wersji: „Dla tej iteracji cel starszy niż źródło jest blokowany, bez override; sama kolejność nie dowodzi zgodności”; brak wartości zwraca niepotwierdzoną zgodność, a nie sukces.
- [x] T005 Zidentyfikuj i zabezpiecz w `internal/migrationprotocol/` oraz `internal/controller/migration_execution_gate.go` istniejące niezmienniki UID, etapu, digestu, oddzielnych zgód i one-shot dispatch, uwzględniając odczyt starych requestów i status tylko jako projekcję.

**Checkpoint**: Polityka porównania i niezmienniki istnieją; nie usuwaj jeszcze kontroli bez zastąpienia ich bezpieczeństwem odpowiednich etapów.

## Phase 3: User Story 1 — Przygotowanie migracji nowej wersji (P1) 🎯

**Goal**: Przedstawić obserwowane możliwości i blokady bez wymagania listy dokładnych wersji.

**Independent Test**: Uruchom preflight z nowym numerem HA, obsługiwanymi możliwościami, następnie z brakującą funkcją, niechronionym agentem, odmową dostępu i timeoutem; sprawdź nazwane wyniki i remediation.

### Tests for User Story 1

- [x] T006 [P] [US1] Dodaj testy odczytu funkcji backupu, brakującej/niepełnej odpowiedzi, ochrony i unikalności agenta oraz braku sekretów w `internal/migration/backup_preflight_test.go` i `internal/haclient/backup_test.go`.
- [x] T007 [P] [US1] Dodaj testy JSON `migration-preflight/v1`, oddzielenia `controllerChecks`/`freshChecks`, generacji, pending archiwum i remediation w `cmd/migrate/preparation_contract_test.go` oraz `cmd/migrate/testdata/preflight-ready.json`.
- [x] T008 [P] [US1] Dodaj testy braku literalnego wpisu wersji, niemożliwej obserwacji celu oraz odmowy uprawnień w `internal/migration/preflight_test.go`.
- [x] T047 [US1] Dodaj przed implementacją testy w `internal/haclient/`, `internal/migration/`, `internal/controller/` i `cmd/migrate/` dla jawnego `Unknown` dostępności polecenia tworzenia, zgody znającej ograniczenie, maksymalnie jednego dispatch, jednoznacznego braku polecenia, utraty odpowiedzi i blokady pozostałych wymaganych `Unknown`; nie traktuj odczytu konfiguracji jako dowodu dostępności tworzenia.

### Implementation for User Story 1

- [x] T009 [US1] Rozszerz read-only obserwacje w `internal/haclient/backup.go` i `internal/migration/backup_preflight.go` o dostępność obserwowalnych funkcji, kompletny scope i chronionego agenta; nie wywołuj mutujących operacji jako sondy. Niepotwierdzoną read-only dostępność samego polecenia tworzenia oznacz osobno jako `Unknown`, nie jako sukces.
- [x] T010 [US1] Zastąp exact-match źródła i celu etapowymi obserwacjami w `internal/migration/preflight.go`, zachowując istniejące kontrole UID, storage, izolacji i uprawnień; nieznane albo niekompletne wymagane możliwości blokują odpowiedni etap, z wyłącznie określonym w FR-005 wyjątkiem pojedynczej zatwierdzonej próby dla dostępności polecenia tworzenia.
- [x] T011 [US1] Zapewnij w `api/v1alpha1/homeassistantmigration_types.go`, `internal/migration/preflight.go` i `internal/controller/migration_operation.go` kontrakt: „Kontrola ma stabilny ID, etap, wynik `Pass` / `Fail` / `Unknown`, bezpieczny reason i remediation oraz tożsamość obserwowanego źródła lub celu.”
- [x] T012 [US1] Zaimplementuj etapową agregację w `internal/migration/preflight.go` i `internal/controller/migration_execution_gate.go`: „Brak archiwum przed backupem to `Unknown` z powodem oczekiwania, nigdy `Pass`; gotowość jest liczona tylko z kontroli wymaganych dla bieżącego etapu.” Uwzględnij wyłącznie wyjątek FR-005, zachowując widoczny wynik `Unknown` i jawną zgodę znającą ograniczenie.
- [x] T013 [US1] Rozszerz `cmd/migrate/preflight.go` i `cmd/migrate/version.go` o czytelne reason/remediation i informację o profilu formatu, zachowując nazwy, typy i semantykę istniejących pól JSON albo jawnie wersjonując zmianę.
- [x] T014 [US1] Uruchom testy `internal/haclient/`, `internal/migration/` i `cmd/migrate/`; zweryfikuj, że brak CLI nie jest warunkiem wykonania, a dane źródłowe i hasła nie pojawiają się w wynikach.

**Checkpoint**: US1 jest niezależnie testowalna jako informacyjny preflight; nie dopuszcza jeszcze restore bez kontroli US2/US3.

## Phase 4: User Story 2 — Bezpieczne sprawdzenie archiwum i celu (P1)

**Goal**: Rozpoznawać faktyczny bezpieczny profil i blokować niepotwierdzone restore, zachowując historyczne dowody.

**Independent Test**: Sprawdź poprawny profil przy nowym numerze wersji oraz błędny klucz, uszkodzenie, nieznany format, rozbieżne metadane, starszy cel i oba historyczne profile.

### Tests for User Story 2

- [x] T015 [P] [US2] Dodaj fixture i testy w `internal/migration/archive_validation_test.go` oraz `internal/migration/securetar_v3_test.go` dla znanego formatu z nową wersją, błędnego klucza, uszkodzeń, braku final tag, limitów, nieznanego formatu i rozbieżności metadane/źródło.
- [x] T016 [P] [US2] Dodaj w `internal/migration/archive_store_test.go` i `internal/migration/restore_executor_test.go` testy historycznych profilów obu wersji, wersji walidatora, wiązań PVC/descriptor/klucz/digest i niepełnych immutable dowodów.
- [x] T017 [P] [US2] Dodaj w `internal/migration/compatibility_test.go` oraz osobnym `internal/migration/target_capability_test.go` testy starszego, równego i nowszego celu, custom/prerelease, niedostępnego celu i różnicy między deklaracją a uruchomionym HA.

### Implementation for User Story 2

- [x] T018 [US2] W `internal/migration/archive_validation.go` i `internal/migration/securetar_v3.go` rozpoznawaj profil na podstawie rzeczywistych bajtów: „Decyzja wynika z faktycznych bajtów, po pełnym uwierzytelnieniu szyfrowanej zawartości i sprawdzeniu struktury w istniejących limitach”; nie rozluźniaj istniejących limitów ani reguł TAR.
- [x] T019 [US2] Powiąż niezależnie obserwowaną wersję źródła z metadanymi archiwum w `internal/migration/backup_source_evidence.go`, `internal/migration/archive_ready.go` i `internal/migration/archive_validation.go`; rozbieżność lub brak dowodu blokuje restore.
- [x] T020 [US2] W `internal/migration/compatibility.go` i `internal/migration/backup_archive_observer.go` publikuj wersjonowany profil formatu niezależny od numeru HA; „Wartość profilu nie jest generowana z niezweryfikowanego numeru HA.”
- [x] T021 [US2] Uzgodnij walidację descriptorów w `internal/migration/archive_ready.go`, `internal/migration/archive_validation_proof.go` i `internal/migration/restore_executor.go`; zachowaj oba historyczne profile i ich właściwe wersje walidatora bez przepisywania immutable ConfigMap, a niepełne dowody kieruj do bezpiecznej ponownej walidacji.
- [x] T022 [US2] Dodaj wiarygodną read-only obserwację możliwości i wersji celu w `internal/haclient/migration_restore.go`, `internal/migration/restore_executor.go` i `internal/controller/migration_onboarding_stage.go`; nie zakładaj, że deklaracja lub dostępność endpointu dowodzi skutecznego restore.
- [x] T023 [US2] Zastosuj porównanie z T004 w ścieżce restore `internal/migration/restore_executor.go` i `internal/controller/migration_execution.go`; brak wiarygodnej wersji, downgrade i niespójny obraz celu blokują dispatch z reason/remediation.
- [x] T024 [US2] Uruchom testy archiwum, kryptografii, legacy i restore w `internal/migration/`; potwierdź zachowanie istniejących dowodów i brak wykonania restore dla wszystkich negatywnych przypadków.

**Checkpoint**: Odtworzenie jest dopuszczane tylko dla faktycznie zweryfikowanych archiwów i celu, niezależnie od preflightu US1.

## Phase 5: User Story 3 — Aktualna decyzja w momencie wykonania (P1)

**Goal**: Operator i worker samodzielnie sprawdzają aktualne dowody bez naruszania one-shot dispatch.

**Independent Test**: Po poprawnym preflight zmień scope, tożsamość źródła/celu, klucz lub archiwum; wykonaj etap bez CLI, a następnie zasymuluj restart i nieznany wynik.

### Tests for User Story 3

- [x] T025 [P] [US3] Dodaj w `internal/controller/migration_execution_safety_test.go` i `internal/controller/migration_execution_gate_test.go` testy podmiany źródła/celu, starych generacji i pominięcia CLI przed backupem i restore.
- [x] T026 [P] [US3] Dodaj w `internal/migration/worker_test.go` i `internal/migration/backup_executor_test.go` testy zmiany agenta/scope/klucza po preflight, braku konfiguracji bez paniki i bezpiecznego zatrzymania przed POST.
- [x] T027 [P] [US3] Dodaj w `internal/controller/migration_state_machine_test.go` i `internal/migration/restore_executor_test.go` testy utraty receipt, restartu, nieznanego wyniku oraz ograniczenia do jednego dispatch bez ponownego POST.

### Implementation for User Story 3

- [x] T028 [US3] Zastąp exact-match i usuń potencjalną panikę `config == nil` w `internal/migration/worker.go`; przed backupem ponów read-only kontrole możliwości i przypiętego klucza, niezależnie od wcześniejszego CLI.
- [x] T029 [US3] Ponownie odczytuj autorytatywne dane i wymagane zgody przy starcie w `internal/controller/migration_execution.go`, `internal/controller/migration_operation.go` i `internal/migration/backup_executor.go`; zmiany wymagających zgody wiązań unieważniają poprzednią decyzję.
- [x] T030 [US3] Wymuś świeże kontrole celu i dowodów archiwum przed restore w `internal/migration/restore_executor.go` oraz `internal/controller/migration_onboarding_stage.go`, wiążąc UID operacji, request/stage, źródło/cel, klucz i digest z obowiązującą zgodą.
- [x] T031 [US3] Zachowaj w `internal/migration/backup_resolution.go`, `internal/controller/migration_state_machine.go` i `internal/migrationprotocol/` odtwarzanie stanu po restarcie i trwały one-shot: „Przy nieznanym wyniku brak automatycznego ponowienia.”
- [x] T032 [US3] Uruchom testy bezpieczeństwa i restartu w `internal/controller/` oraz `internal/migration/`; sprawdź ścieżki z nieobecnym CLI i nie ujawniaj sekretów w statusie, logach i błędach.

### Odzyskiwanie nieznanego wyniku backupu — dwie jawne ścieżki

**Zasada**: Najpierw zaproponuj ustalenie wyniku istniejącej próby. Nowa próba jest osobną decyzją administratora, nigdy automatycznym retry ani ponownym użyciem znacznika dispatch. Nie zakładaj, że nazwa, czas, poprawność archiwum lub samo wskazanie backupu dowodzą jego pochodzenia. Ustal sposób zgodny z istniejącym limitem jednego requestu na etap; w razie potrzeby nowa próba wymaga nowej operacji migracji lub jawnie wersjonowanego rozszerzenia protokołu.

- [x] T040 [US3] Zbadaj w `internal/migration/backup_resolution.go`, `internal/migrationprotocol/`, `internal/controller/migration_state_machine.go` i `cmd/migrate/` obecne możliwości rozstrzygania `Unknown`, dostępne dowody powiązania backupu z requestem oraz możliwość odnalezienia backup ID w HA; sprawdź, czy unikalna nazwa może być nadana bez zmiany zatwierdzonego scope i ochrony. Zapisz w `research.md` macierz dowodów, przypadki wymagające `Unknown` i wybór nowej operacji albo wersjonowanego protokołu, uwzględniając limit jednego requestu na etap, konkurencję, restart, upgrade i zachowanie starych dowodów; nie traktuj nazwy ani braku backupu na liście jako rozstrzygającego dowodu.
- [x] T041 [US3] Przed implementacją dodaj testy ścieżki B w `internal/migration/backup_resolution_test.go`, `internal/controller/` i `cmd/migrate/`: wskazanie konkretnego backup ID, poprawne i niepełne dowody, podobne lub wieloznaczne backupy, zmienione źródło/scope/klucz/agent, błędy odczytu, restart oraz brak sekretów. Brak wiarygodnego związku z próbą pozostawia `Unknown` i nie uruchamia restore ani ponownego backupu.
- [x] T042 [US3] Zaimplementuj ścieżkę B w `internal/migration/backup_resolution.go`, `internal/controller/`, `internal/migrationprotocol/` i `cmd/migrate/`: pokaż bezpieczne znane informacje diagnostyczne, przyjmij wskazany backup ID i ponownie odczytaj wiarygodne dowody; wymagaj trwałego powiązania z oryginalną operacją i requestem oraz pełnej walidacji archiwum przed dalszym etapem. Nie przedstawiaj samej obserwacji jako receipt ani dowodu pochodzenia.
- [x] T043 [US3] Przed implementacją dodaj testy ścieżki A w `internal/controller/`, `internal/migrationprotocol/` i `cmd/migrate/`: jawna zgoda na nową próbę, oddzielna tożsamość requestu/operacji, zachowanie starych dowodów, konkurencyjne żądania, restart i utrata odpowiedzi. Samo oczekiwanie, brak backupu na liście ani restart nie mogą uruchomić nowej próby.
- [x] T044 [US3] Zaimplementuj ścieżkę A w `internal/controller/`, `internal/migrationprotocol/` i `cmd/migrate/` zgodnie z wynikiem T040: wymagaj świadomej decyzji i nowego zatwierdzenia po ostrzeżeniu o możliwych dwóch backupach, równoległej pracy, zajęciu miejsca i retencji; ponownie sprawdź wszystkie warunki bezpieczeństwa i zachowaj one-shot dla każdej próby. Nie modyfikuj ani nie usuwaj istniejących receiptów i znaczników.
- [x] T045 [US3] Przetestuj obie ścieżki jednostkowo i integracyjnie (kontroler, trwałe obiekty i mock HA), w tym brak lub utratę odpowiedzi, brak niezawodnego backup ID, równoczesne próby, restart i niepotwierdzone pochodzenie; potwierdź brak automatycznego retry i brak restore bez pełnych dowodów. Dodaj scenariusz E2E odzyskania i nowej próby w izolowanym klastrze; niedostępną infrastrukturę zgłoś jako niewykonaną walidację, nie PASS.
- [x] T046 [US3] Po T033 uaktualnij `docs/how-to/migrate-existing-instance.md` oraz kontrakty i materiały w `specs/002-check-migration-compatibility/`: opisz wybór ścieżki B lub A, sposób odnalezienia ID tylko tam, gdzie został rzeczywiście zweryfikowany, ograniczenia i ostrzeżenia; odróżnij istniejącą eksperymentalną obserwację od nowej funkcjonalności.

**Walidacja T043–T045:** testy kontraktowe zgody, izolacji operacji, współbieżności, restartu i utraconej odpowiedzi przechodzą, w tym wybrane scenariusze z `-race`. Test kontrolera sprawdza brak użytecznej obserwacji i restart bez nowej próby; nie symuluje pustej listy HA, ponieważ obecna ścieżka odzyskiwania nie odczytuje listy backupów. Test `TestMigrationRecoveryRetryOnCluster` przeszedł na osobnym klastrze k3d z uruchomionymi binariami CLI i workera, obiektami Kubernetes oraz sieciowym mockiem HA. Nie uruchamia produkcyjnego managera, workera w Podzie ani prawdziwego HA: takiej pełnej walidacji nie wykonano.

**Checkpoint**: Zmiana środowiska po preflight nie pozwala na użycie starego dowodu ani ponowne niebezpieczne wykonanie.

## Phase 6: Polish & Cross-Cutting Concerns

**Purpose**: Dokumentacja, upgrade i dowód rzeczywistej migracji.

- [x] T033 [P] Uaktualnij `docs/how-to/migrate-existing-instance.md` i `docs/reference/compatibility.md`: opisz kontrole etapowe, ograniczenia profilu, downgrade/prerelease, nieznane wyniki, stare dowody i brak gwarancji restore.
- [x] T034 Zweryfikuj i w razie zmiany API wygeneruj CRD, deepcopy, chart i referencje z `api/v1alpha1/`, `config/crd/`, `charts/homeassistant-operator/` i `docs/reference/api.md` przy użyciu celów `Makefile`; nie nadpisuj cudzych zmian.
- [x] T035 W `test/e2e/migration_cli_test.go`, `test/e2e/migration_restore_full_test.go` i właściwych testach upgrade dodaj scenariusze dwóch wcześniejszych i jednej niewymienionej stabilnej wersji, mixed-version komponentów, restartu i podmiany dowodów.
- [x] T036 Wykonaj `make test`, `make lint`, `make helm-verify` oraz lokalne scenariusze z `specs/002-check-migration-compatibility/quickstart.md`; zapisz rzeczywiste wyniki i ewentualne braki narzędzi.
- [ ] T037 W dedykowanym klastrze wykonaj `HA_VERSION=2026.11.0 make test-e2e-migration-cli`, analogicznie dla `2026.12.2` i dodatkowej rzeczywistej stabilnej wersji bez wpisu; zweryfikuj backup, upload, restore i dane oraz zapisz wynik w `docs/reference/compatibility.md`. Przebiegi na `161ba04` przeszły, ale po integracji z nowszym `dev` wymagają powtórzenia.
- [ ] T038 Przeprowadź test użyteczności SC-006 na uczestnikach oraz audyt sekretów, uprawnień, izolacji i oddzielnych zgód według `specs/002-check-migration-compatibility/spec.md`; odnotuj wynik i pozostaw zadanie otwarte, jeśli warunki nie są spełnione.
- [ ] T039 Porównaj wykonanie z FR-001–FR-014 oraz SC-001–SC-006 w `specs/002-check-migration-compatibility/spec.md`, przejrzyj diff i wyniki upgrade/E2E, a niedowiedzione wymagania pozostaw nieukończone.

## Dependencies & Execution Order

### Phase Dependencies

`Phase 1 → Phase 2 → US1/US2 → US3 → Phase 6`. Testy poszczególnych historii można projektować równolegle po T005, ale końcowa bramka wykonania US3 wykorzystuje obserwacje US1 i profil US2. Nie usuwać starego zabezpieczenia zanim nowe egzekwowanie zostanie zintegrowane i przetestowane.

### User Story Dependencies

- **US1**: po T005; T006–T008 i T047 przed T009–T013, T014 po implementacji. Testuje niezależny informacyjny preflight, nie autoryzuje restore.
- **US2**: po T005; T015–T017 przed T018–T023; T019/T020 przed T021, T022 i T004 przed T023. Może być testowana z izolowanymi dowodami, niezależnie od CLI US1.
- **US3**: po T014 i T024 dla kompletnych bramek; T025–T027 przed T028–T031; T032 po implementacji.
- **Odzyskiwanie backupu**: T040 przed projektowaniem obu ścieżek; T041 przed T042, T043 przed T044; T045 po T042 i T044; T046 po T033 i potwierdzeniu rzeczywistego zachowania. Zachować zależności US3 i wykonać przed końcową walidacją T036–T039.
- **Phase 6**: po ukończeniu historii; T033 może powstawać wcześniej, lecz musi opisywać rzeczywiste zachowanie. T037 wymaga izolowanego środowiska; T038 wymaga uczestników.

### Parallel Opportunities

- **US1**: T006, T007 i T008 — osobne pliki testowe.
- **US2**: T015 i T016 — odrębne testy; T017 dotyka również `compatibility_test.go` z T003, więc tylko po T003. Nie wykonywać równolegle zmian tych samych plików z US1.
- **US3**: T025 i T026 dotyczą innych plików; T027 współdzieli `restore_executor_test.go` z T016, więc po T016.
- T033 może powstawać niezależnie od testów, ale po scaleniu implementacji wymaga aktualizacji i przeglądu.

## Implementation Strategy

**MVP**: Fazy 1–3 dostarczają wyłącznie czytelny, niezależnie testowalny preflight. Nie należy przedstawiać go jako gotowości do bezpiecznego restore bez US2 i US3.

**Incremental delivery**: Następnie US2 (profil i cel), US3 (świeże gate i recovery), na końcu całościowa walidacja. Zaznaczaj zadania dopiero po wykonaniu wskazanych prac i ich wymaganej walidacji; nie uznawaj mocka za dowód rzeczywistego restore.
