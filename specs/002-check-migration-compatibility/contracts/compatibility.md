# Kontrakt kompatybilności migracji

## CLI i status

- Zachować `preflight --namespace <ns> --name <name> --output json` oraz kontrakt `migration-preflight/v1`, w tym `checks`, `controllerChecks`, `freshChecks`, `ready`, `reasons`. Ewentualne nowe pola są opcjonalne i kompatybilne; `version` nie może bez zapowiedzianej wersji schematu zmienić typu istniejących pól.
- Każdy check ma stabilne ID, `Pass`, `Fail` lub `Unknown`, reason i niepustą remediation dla braku sukcesu. Archiwum przed backupem: `Unknown` / `ArchivePending`, nie `Pass`; `ready` jest oceniane względem wymagań bieżącego etapu, a nie ignoruje nieznanych warunków wymaganych przez etap.
- Wynik statusu jest oznaczony generacją/świeżością i oddzielony od świeżej obserwacji CLI. Brak uprawnień, timeout, brak funkcji i niepełny wynik nie mogą skutkować zielonym wynikiem. Nie zwracać tokenu, hasła, surowych odpowiedzi HA ani zawartości archiwum.

## Polityka etapów

| Etap | Minimalne dowody przed dispatch |
|---|---|
| Backup | autorytatywna tożsamość źródła/celu; wymagane odczytowe funkcje i ustawienia scope, agent i ochrona; aktualna przypięta tożsamość klucza; wymagane zgody i izolacja |
| Restore | powyższe powiązania istotne dla restore; uwierzytelniony i strukturalnie poprawny profil faktycznego archiwum; źródłowa wersja zgodna z metadanymi; porównywalna stabilna wersja uruchomionego celu nie starsza od źródła; dostępny wymagany read-only interfejs celu; zatrzymane źródło i oddzielna zgoda |

Przed powstaniem archiwum nie wymaga się końcowego dowodu archiwum do rozpoczęcia backupu. Operator i worker wykonują niezależne, świeże kontrole w odpowiednich granicach; status lub wcześniejszy wynik CLI nie są zgodą na dispatch. Bezpieczna read-only obserwacja nie gwarantuje, że przyszłe restore się powiedzie.

Jedynie dostępność samego polecenia tworzenia backupu może pozostać `Unknown` bez blokowania jednej zatwierdzonej próby: brak wiarygodnej read-only obserwacji jest osobno widoczny, administrator zatwierdza próbę znając ograniczenie, a wszystkie inne wymagane kontrole muszą przejść. Potwierdzony brak polecenia blokuje etap. Trwały one-shot powstaje przed wysłaniem; odpowiedź potwierdzająca przyjęcie nie dowodzi ukończenia, a niejednoznaczna odpowiedź pozostaje `Unknown` bez automatycznego ponowienia.

## Profil i dane historyczne

- Obsługiwany format to metadata v2 + SecureTar v3 + gzip/TAR, przy pełnej autentykacji, strukturze, limitach i powiązaniu do digestu, PVC, immutable descriptora, dowodu źródła i przypiętego klucza.
- Obsłużyć historyczne `ha-container-2026.11.0-securetar-v3` i `ha-container-2026.12.2-securetar-v3` z właściwą wersją walidatora i istniejącymi wiązaniami. Nie zmieniać immutable dowodów, a niekompletne kierować do bezpiecznej ponownej walidacji.
- Nowe formaty/kryptografia, błędny klucz, rozbieżność wersji źródło/metadane, zmiana digestu lub brak wiarygodnego dowodu celu blokują restore. Downgrade, prerelease i custom tags są blokowane w tej iteracji.

## Concurrency, recovery i testy

Przed dispatch re-read aktualnych powiązań i odpowiednich zatwierdzeń; każda istotna zmiana powoduje rewalidację i nową zgodę. Trwały attempt/dispatch pozostaje one-shot; restart, timeout lub nieobecny receipt nie pozwalają na kolejny POST. Testy obejmują wersje bez wpisu, dwie legacy, nieznany profil, bad key/tampering, odmowę dostępu, podmianę zasobów, restart, mixed-version upgrade, brak CLI i weryfikację rzeczywistego restore.

Po nieznanym wyniku administrator może wskazać backup ID do read-only obserwacji; nazwa, czas, wynik walidacji i samo wskazanie nie są dowodem związku z requestem. Bez wiarygodnego trwałego powiązania wynik pozostaje `Unknown`. Alternatywnie administrator może jawnie zatwierdzić odrębną nową próbę po ostrzeżeniu o możliwych dwóch backupach i skutkach dla zasobów oraz retencji. To nie jest retry starego requestu: wymaga nowej tożsamości, świeżych kontroli, nowej zgody i oddzielnego trwałego one-shot; wcześniejsze dowody i znaczniki muszą pozostać dostępne.

`backup-outcome observe` przyjmuje kandydacki ID; przed zapisaniem wskazówki wymaga oryginalnego, prawidłowo powiązanego receipt `Accepted` z tym samym ID. `ConfirmationRequired` nie zapisuje żądania, a `ObservationRequested` nie oznacza zweryfikowanego archiwum ani zgody na restore. Dawny eksperymentalny `ObserveExternalResult` i jego immutable wskazówki nie stanowią same w sobie dowodu pochodzenia. `backup-outcome retry` wymaga już utworzonej niezależnej operacji z osobnym magazynem, flag `--confirm` i `--acknowledge-duplicate-risk`; zapisuje wyłącznie związaną z UID zgodę na ryzyko, bez dispatchu i bez zastępowania zgód backupu. Brak lub błąd odczytu listy backupów nie rozstrzyga wyniku ani nie autoryzuje nowej próby.
