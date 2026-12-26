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

### Wersja działającego celu podczas onboardingu

Dokumentacja [WebSocket HA](https://developers.home-assistant.io/docs/api/websocket/) pokazuje `ha_version` w pierwszym `auth_required`, przed wysłaniem tokenu. Proxy onboardingu udostępnia ograniczoną projekcję wersji uzyskaną z powitania loopback, bez przekazywania WebSocket ani tokenu; worker łączy ją z ponownie odczytanym UID i deklaracją celu oraz wersją z dowodu źródła. Rzeczywista siła wiązania zależy od profilu transportu: izolowany proxy używa przypiętego mTLS, zaś profil trusted-homelab korzysta z HTTP i nie zapewnia kryptograficznej tożsamości ani poufności.

W przypiętym [kodzie HA onboarding](https://github.com/home-assistant/core/blob/5dcbc1d5/homeassistant/components/backup/onboarding.py) rejestracja widoków backupu obejmuje info, upload i restore. Proxy wykonuje wyłącznie GET do trasy restore i traktuje `405` z `Allow: POST` jako informację o reklamowanej trasie, nie jako dowód skutecznego restore; worker dodatkowo ponownie odczytuje szczegóły wybranego backupu. Test routera aiohttp w lokalnych obrazach HA 2026.11.0 i 2026.12.2 zwrócił `405 POST`, co nie jest E2E ani gwarancją dla przyszłych wersji. Upload i restore nie są wysyłane jako sondy.

## Rewalidacja, stan i bezpieczeństwo

**Decision**: Wyodrębnić ocenę etapową i kontrolować ją w operatorze i workerze przed odpowiednią operacją, wiążąc z request UID, źródłem, celem, dowodami, zakresem, referencją klucza i digestem archiwum. Ponownie odczytywać krytyczne dane z autorytatywnego źródła tuż przed nieodwracalnym dispatch; po utracie obserwacji nigdy nie wyciągać wniosku, że żądanie nie nastąpiło. Wynik CLI jest informacyjny.

**Rationale**: ADR 0001/0003/0004: stary status lub zgoda nie dowodzi bieżącej rzeczywistości; workers oraz trwałe dispatch markers chronią przed ponownym POST.

**Alternatives considered**: Jednorazowy preflight w CLI albo zgoda „na wszystko” — odrzucone.

Obecna ścieżka `worker.go:observeWorkerProfile` w przypadku `config == nil` może odwołać się do `config.Version`; nowa implementacja musi obsłużyć brak konfiguracji jako `Unknown` bez paniki i dodać test.

### Odzyskiwanie nieznanego wyniku backupu — T040

**Historyczna obserwacja T040, przed T042/T044; nie jest opisem obecnego CLI.** `DispatchBackupOnce` zapisuje atomowy claim przed wysłaniem i dopiero po odpowiedzi zapisuje `Accepted` z ID; awaria pomiędzy nimi pozostawia `Dispatching` bez ID. `migrationObservedStage` traktuje nieaktywny `Dispatching` jako `Unknown`. `ValidateAccepted` dopuszcza co najwyżej jeden request każdego etapu. `ReadBackupResolution` odczytuje wskazane ID i aktualny chroniony scope, lecz jego wynik jest obserwacją, nie niezależnym receipt. W czasie badania nie było dedykowanego polecenia `backup-outcome`; wcześniejsza eksperymentalna obserwacja nie dowodzi pochodzenia.

| Dostępne dane | Co można ustalić | Decyzja dla pierwotnej próby |
|---|---|---|
| Związany z requestem trwały `Accepted` z ID zapisany przez worker przed utratą stanu | ID otrzymano w odpowiedzi na ten dispatch, o ile własność, UID, request, źródło i scope są poprawne | Można obserwować dokładnie to ID; przed restore nadal wymagana jest pełna walidacja i wszystkie aktualne powiązania |
| Zachowany niezależny dowód przypinający to samo ID do odpowiedzi pierwotnego dispatch, z wiarygodnym pochodzeniem i nienaruszonymi wiązaniami | Identyfikator można powiązać z próbą niezależnie od wskazania administratora | Kandydat do ścieżki B po weryfikacji pochodzenia dowodu, ID, źródła, scope, klucza, agenta i archiwum; sam wpis JSON z ID nie wystarcza |
| Wyłącznie `Dispatching`, wskazany ID, lista HA, nazwa, czas, poprawny format lub pasujący scope | Backup istnieje albo jest podobny, ale może pochodzić z harmonogramu lub innej równoczesnej próby | `Unknown`; brak restore i brak automatycznego powtórzenia |
| Brak ID na liście, błąd agenta/odczytu, retencja lub utrata receipt | Nie da się wykluczyć wysłania lub późniejszego utworzenia/usunięcia backupu | `Unknown`; brak w inwentarzu nie dowodzi braku dispatch |
| Stary immutable `BackupSourceEvidence` lub descriptor wytworzony przez eksperymentalną ścieżkę wskazanego ID | Własność i niezmienność dowodzą integralności zapisu, ale nie tego, jak ustalono pochodzenie ID | Nie traktować automatycznie jako niezależnego powiązania; ustalić łańcuch pochodzenia lub pozostać przy `Unknown` |

**Luka wykryta w T040:** ówczesne `observedBackupReceipt` potrafiło utworzyć w pamięci `Accepted` z podanego przez użytkownika evidence. Sama niezmienność późniejszych obiektów nie zamienia wskazania w dowód związku z oryginalnym dispatch. T042 dodało wymaganie rzeczywistego, związanego receipt `Accepted` zarówno dla dedykowanego CLI, jak i w produkcyjnym obserwatorze; stare wskazówki nie uzyskują przez to wstecznie silniejszego pochodzenia.

**Odnalezienie ID i nazwa.** Kod HA [websocket.py, przypięta rewizja](https://github.com/home-assistant/core/blob/5dcbc1d5/homeassistant/components/backup/websocket.py) udostępnia `backup/info` (inwentarz i błędy agentów) oraz `backup/details` dla konkretnego ID. Mogą pomóc człowiekowi znaleźć kandydatów, ale retencja, błędy, inne backupy i brak identyfikatora requestu wykluczają traktowanie wyniku jako rozstrzygającego. `backup/generate_with_automatic_settings` nie przyjmuje nazwy w żądaniu; bierze wspólną nazwę z zapisanej konfiguracji. Oddzielny `backup/generate` przyjmuje nazwę i inne parametry, ale zmienia ścieżkę i semantykę zatwierdzonego automatycznego scope. Zmiana wspólnej konfiguracji nazwy wprowadza wyścig z harmonogramem i innymi użytkownikami; nie wykazano, że jest bezpieczna i bez zmiany zatwierdzonego scope. Nawet unikalna nazwa nie stanowi niezależnego dowodu.

**Decyzja dla nowej próby:** wybrać **nową operację migracji z nowym UID**, nowym requestem, nowymi zgodami i świeżymi kontrolami; nie rozszerzać v1 o drugi backup request. Przed utworzeniem nowej próby administrator musi wyraźnie zaakceptować ryzyko dwóch backupów, równoległej pracy, zajęcia miejsca i retencji. Konkurencyjne nowe operacje nie mogą być uznawane za jedną próbę: każda wymaga osobnego świadomego zatwierdzenia, izolacji i własnego one-shot. Starej operacji, claimów, receiptów i immutable dowodów nie nadpisywać ani automatycznie usuwać; własność powiązana z UID oznacza też, że usunięcie starej operacji może spowodować garbage collection jej obiektów, więc nowa ścieżka nie może tego robić.

Restart i upgrade odczytują istniejące requesty i markery bez reinterpretacji `Unknown` jako pozwolenia na POST. V1 i stare dowody pozostają czytelne bez przepisywania; dowody bez weryfikowalnego pochodzenia nie otrzymują wstecznie silniejszej semantyki. T043–T045 obejmują testy oddzielnych tożsamości i zgód, konkurencji, ponownego odczytu wiązań, restartu i utraty odpowiedzi. Wynik testu klastrowego z mockiem HA nie jest dowodem pełnej migracji rzeczywistej instancji.

## Kontrakt i testy

**Decision**: Zachować istniejący `migration-preflight/v1` i istniejące pola CLI/version; nowe pola dodawać kompatybilnie lub jawnie wersjonować, `Unknown`/pending nie zezwala na etap wymagający danej kontroli poza wąskim wyjątkiem dostępności polecenia backupu opisanym wyżej. Testować tampered data, no-access, restart, concurrency, mixed components oraz upgrade i realny restore na dwóch wcześniej obsługiwanych wersjach i trzeciej, która nie ma wpisu w tabeli wersji.

**Rationale**: `ReadPreflight` i istniejące golden tests są kontraktem; podmiana istniejących pól lub usunięcie listy z `version` bez ścieżki zgodności może zepsuć użytkowników. Parser testowy nie dowodzi działania realnego HA.

**Alternatives considered**: Tylko unit tests lub tylko E2E — odpowiednio niewystarczające dla recovery i zbyt słabe do izolowania wszystkich błędów.
