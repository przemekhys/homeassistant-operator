# Phase 0: Badania i decyzje

## Zakres możliwości i wiarygodność

**Decision**: Korzystać z read-only obserwacji aktualnych funkcji HA, chronionego agenta i konfiguracji przed backupem, a przed restore także z rzeczywiście zweryfikowanego profilu archiwum, wiarygodnej wersji źródła i celu oraz dostępnych funkcji celu. Nie wywoływać backup/restore ani mutacji jako sondy. Niewykrywalną lub niejednoznaczną możliwość oznaczyć `Unknown`; nieznane kontrole wymagane dla etapu blokują go, z jednym opisanym niżej wyjątkiem dotyczącym wyłącznie dostępności polecenia tworzenia backupu.

**Rationale**: Odczyt konfiguracji nie dowodzi zachowania każdej przyszłej wersji. Preflight w `cmd/migrate/preflight.go` używa `ReadPreflight` i jest tylko projekcją; obecne kontrole już rozróżniają `Pass`, `Fail`, `Unknown`.

**Alternatives considered**: Dowolna wersja na podstawie semver lub udany odczyt jednej odpowiedzi jako dowód wszystkich funkcji — odrzucone; aktywne sondowanie mutacją — niebezpieczne.

### Dostępność polecenia tworzenia backupu

**Badanie**: W dokumentacji WebSocket HA nie znaleziono udokumentowanego read-only wykazu zarejestrowanych poleceń; `supported_features` dotyczy funkcji połączenia, a `get_services` akcji, nie poleceń WebSocket. W lokalnych obrazach 2026.11.0 i 2026.12.2 kod rejestruje polecenie tworzenia oraz polecenia odczytu w tej samej funkcji. Jest to obserwacja tych obrazów, nie gwarancja innych wersji ani dowód dla uruchomionej instancji. Źródła: [dokumentacja WebSocket](https://contributors.home-assistant.io/core/internals/websocket-api/) i [kod integracji backupu](https://github.com/home-assistant/core/blob/5dcbc1d5/homeassistant/components/backup/websocket.py).

**Decision**: Wyłącznie dla dostępności samego polecenia tworzenia, gdy brak read-only dowodu, pokazać `Unknown` i dopuścić jeden dispatch po jawnej zgodzie znającej ograniczenie oraz pozytywnej ocenie wszystkich pozostałych wymaganych kontroli. Nie sondować mutacją i nie interpretować `Unknown` jako `Pass`. Jednoznacznie stwierdzony brak polecenia blokuje etap; po niejednoznacznym wyniku brak automatycznego retry. Ta decyzja zmienia wcześniejszy bezwyjątkowy zapis o blokadzie `Unknown`, ale nie dotyczy ochrony, scope, tożsamości, zgód, izolacji ani dowodów restore.

## Profil archiwum i historyczne dowody

**Decision**: Zastąpić profile tworzone z numeru HA stabilnym identyfikatorem realnego formatu: metadata v2, SecureTar v3, gzip/TAR i konkretny validator. Utrzymać granice rozmiaru, autentykację pełnego ciphertextu i tagu końcowego, weryfikację CRC/struktury oraz brak ekstrakcji. Powiązać wersję w metadanych z niezależnie obserwowanym źródłem, zamiast tylko sprawdzać, czy występuje na liście. Obsłużyć oba historyczne identyfikatory przez osobne jawne ścieżki odczytu i zachować ich validator semantics; w razie braku dowodów bezpiecznie wymagać ponownej walidacji, bez edycji immutable obiektów.

**Rationale**: `archive_validation.go` ma bounded parser; `archive_ready.go` wymaga dokładnego profilu i validator version, a `restore_executor.go` obecnie sprawdza inny warunek wersji walidatora. Metadane nie są obecnie wprost związane z `HomeAssistantVersion` ze source evidence. Nowy kod musi ujednolicić decyzje obu ścieżek i nie reinterpretować starych nazw bez dowodu.

**Alternatives considered**: Akceptacja dowolnego profilu albo sam poprawny hash, dynamiczny profil z wersji HA, nadpisanie istniejącego immutable descriptora — odrzucone.

## Wersje i downgrade

**Decision**: Parsować porównywalny format stabilnej kalendarzowej wersji HA `YYYY.M.P`; cel starszy od źródła jest blokowany bez override. Prerelease, nieznana/niestabilna wersja, `latest`, custom tag i brak możliwości wiarygodnej obserwacji są `Unknown` w tej iteracji. Źródło i metadane archiwum muszą być zgodne; deklaracja celu i zaobserwowany uruchomiony cel nie mogą sobie przeczyć. Porządek wersji jest koniecznym warunkiem, nie dowodem kompatybilności.

**Rationale**: Spełnia FR-004 bez ręcznej listy kolejnych patchy i nie interpretuje nieznanych tagów jako bezpiecznych. Używać obserwacji celu dostępnej w fazie onboarding; jeżeli nie istnieje wiarygodny read-only sposób ustalenia wersji lub funkcji, zatrzymać się i wskazać brak dowodu, nie wywoływać restore jako próby.

**Alternatives considered**: Przyjąć tag obrazu bez sprawdzenia tożsamości; przyjąć wszystkie poprawne semver jako bezpieczne; automatyczny override downgrade — odrzucone.

## Rewalidacja, stan i bezpieczeństwo

**Decision**: Wyodrębnić ocenę etapową i kontrolować ją w operatorze i workerze przed odpowiednią operacją, wiążąc z request UID, źródłem, celem, dowodami, zakresem, referencją klucza i digestem archiwum. Ponownie odczytywać krytyczne dane z autorytatywnego źródła tuż przed nieodwracalnym dispatch; po utracie obserwacji nigdy nie wyciągać wniosku, że żądanie nie nastąpiło. Wynik CLI jest informacyjny.

**Rationale**: ADR 0001/0003/0004: stary status lub zgoda nie dowodzi bieżącej rzeczywistości; workers oraz trwałe dispatch markers chronią przed ponownym POST.

**Alternatives considered**: Jednorazowy preflight w CLI albo zgoda „na wszystko” — odrzucone.

Obecna ścieżka `worker.go:observeWorkerProfile` w przypadku `config == nil` może odwołać się do `config.Version`; nowa implementacja musi obsłużyć brak konfiguracji jako `Unknown` bez paniki i dodać test.

### Odzyskiwanie nieznanego wyniku backupu — badanie otwarte

Przewidziano dwie ścieżki: obserwację wskazanego backup ID oraz jawną nową próbę. Aktualna `ReadBackupResolution` sprawdza wskazane szczegóły i bieżący scope, ale sama wprost nie jest receipt ani dowodem pochodzenia. **T040 pozostaje otwarte**: należy sporządzić macierz dostępnych dowodów po utracie odpowiedzi, wskazać wystarczające niezależne powiązania i przypadki nieodwracalnego `Unknown`, zbadać nazewnictwo oraz wybrać nową operację albo jawnie wersjonowany protokół dla nowej próby. Nie zakładać możliwości bezpiecznej korelacji po nazwie lub czasie. Wybór musi uwzględniać limit jednego requestu na etap, zachowanie starych dowodów, konkurencję, restart, zgodność wsteczną i ADR 0001/0008; dopiero następnie można ustalić szczegóły implementacji T042/T044.

## Kontrakt i testy

**Decision**: Zachować istniejący `migration-preflight/v1` i istniejące pola CLI/version; nowe pola dodawać kompatybilnie lub jawnie wersjonować, `Unknown`/pending nie zezwala na etap wymagający danej kontroli poza wąskim wyjątkiem dostępności polecenia backupu opisanym wyżej. Testować tampered data, no-access, restart, concurrency, mixed components oraz upgrade i realny restore na dwóch wcześniej obsługiwanych wersjach i trzeciej, która nie ma wpisu w tabeli wersji.

**Rationale**: `ReadPreflight` i istniejące golden tests są kontraktem; podmiana istniejących pól lub usunięcie listy z `version` bez ścieżki zgodności może zepsuć użytkowników. Parser testowy nie dowodzi działania realnego HA.

**Alternatives considered**: Tylko unit tests lub tylko E2E — odpowiednio niewystarczające dla recovery i zbyt słabe do izolowania wszystkich błędów.
