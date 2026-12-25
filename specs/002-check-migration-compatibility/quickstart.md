# Quickstart: walidacja kompatybilności

Ten przewodnik jest planem walidacji po implementacji, nie dowodem bieżącej obsługi nowych wersji. Uruchamiaj go w osobnym checkout i klastrze testowym; przed skryptami E2E przeczytaj ich tworzenie i sprzątanie zasobów oraz sprawdź nazwę klastra.

## Wymagania

Go zgodne z `go.mod`, `KUBEBUILDER_ASSETS`, Helm z pluginami projektu, Docker/k3d i sieć; osobne testowe instancje HA, chroniony backup i odrębne testowe sekrety. Warianty HA: 2026.11.0, 2026.12.2 oraz rzeczywista dodatkowa stabilna wersja, niewymieniona wcześniej w tabeli, dla której dostępny jest obraz. Nie używać produkcyjnych danych ani kontekstu.

## Lokalne testy i kontrakty

Z katalogu repozytorium:

```sh
export KUBEBUILDER_ASSETS="$(bin/setup-envtest use 1.37 --bin-dir bin -p path)"
go test ./internal/migration ./internal/migrationprotocol ./internal/haclient ./cmd/migrate
go test ./internal/controller ./internal/webhook/v1alpha1
make lint
make helm-verify
```

W razie braku envtest sprawdzić `make setup-envtest`; pobranie narzędzi wymaga dostępności sieci. Po zmianie API sprawdzić stan drzewa przed `make manifests generate`, `make helm-sync`, `make docs-api`: generatory modyfikują pliki. Szczegółowe wymagania: [kontrakt](contracts/compatibility.md), [model](data-model.md).

## Test scenariuszy w izolowanym klastrze

1. Dla źródła o wcześniej niewymienionej wersji sprawdź CLI `preflight`; oczekiwane nazwy kontroli, brak blokady wyłącznie z powodu numeru, archiwum przed backupem `Unknown/Pending`. Usuń uprawnienie do odczytu, wyłącz wymaganą możliwość oraz ustaw niechronionego agenta: wymagany etap jest blokowany z reason/remediation. Oddzielnie sprawdź wyjątek FR-005: niepotwierdzona read-only dostępność samego polecenia tworzenia pozostaje widoczna jako `Unknown` i dopuszcza tylko jedną próbę po świadomej zgodzie oraz pozytywnych pozostałych kontrolach.
2. Utwórz archiwum testowe; sprawdź odrzucenie uszkodzonych danych, błędnego klucza, nieznanego formatu, rozbieżnych metadanych i podmienionych UID/digestów. Potwierdź zachowanie istniejących historycznych descriptorów i brak wycieku sekretów.
3. Przetestuj cel młodszy, równy, starszy, custom oraz brak wiarygodnej wersji; starszy i nieporównywalny nie mogą uruchomić restore. Po preflight zmień klucz, cel, scope i archiwum: każdy przypadek wymaga ponownej oceny i odpowiedniej zgody.
4. Uruchom bez CLI, zrestartuj operator w trakcie, utrudnij odczyt receipt i sprawdź trwały dispatch: nieznany wynik nie prowadzi do kolejnego backup/restore POST. Sprawdź również upgrade istniejącej migracji i zgodność komponentów o różnych wersjach.
5. Zasymuluj utratę odpowiedzi backupu. Sprawdź wskazanie ID z wystarczającymi oraz niewystarczającymi dowodami i odrębną nową próbę po ostrzeżeniu i zgodzie; potwierdź zachowanie starego znacznika, jednorazowy dispatch nowej próby oraz blokadę restore bez pełnych dowodów. Sposób korelacji i model nowej próby muszą być najpierw ustalone w T040.

## Rzeczywisty backup i restore

Po sprawdzeniu skryptu `hack/migration-cli-e2e.sh` i upewnieniu się, że jego jednorazowa nazwa klastra nie jest używana:

```sh
HA_VERSION=2026.11.0 make test-e2e-migration-cli
HA_VERSION=2026.12.2 make test-e2e-migration-cli
HA_VERSION=<dodatkowa-stabilna-wersja> make test-e2e-migration-cli
```

Każdy przebieg musi ukończyć backup, upload, restore i weryfikację danych. W dokumentacji zapisać dokładne wersje, środowisko i wynik; brak obrazu lub infrastruktury nie jest PASS. Przed oznaczeniem SC-006 jako zaliczonego przeprowadzić osobny test z uczestnikami i zachować zbiorczy wynik.
