# Feature Specification: Zgodność migracji oparta na możliwościach

**Feature Branch**: `fix/migration-improvements`

**Created**: 2026-12-14

**Status**: Draft

**Input**: Usunięcie konieczności dopisywania każdego numeru wersji HA na rzecz sprawdzenia możliwości źródła i celu, profilu archiwum oraz ponawianych kontroli bezpieczeństwa.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Przygotowanie migracji nowej wersji (Priority: P1)

Administrator sprawdza, czy źródło i cel mogą bezpiecznie uczestniczyć w migracji, także gdy ich dokładnych numerów wersji nie wpisano wcześniej do operatora.

**Why this priority**: Aktualizacja HA nie powinna automatycznie wymagać nowego wydania operatora.

**Independent Test**: Sprawdzić przygotowanie źródła i celu o niewpisanych wcześniej numerach wersji, z wymaganymi możliwościami i bez nich; porównać wyniki poszczególnych kontroli.

**Acceptance Scenarios**:

1. **Given** nowa wersja źródła i celu udostępnia wymagane funkcje oraz przechodzi kontrole bezpieczeństwa, **When** administrator wykonuje preflight, **Then** sam brak jej numeru na liście nie stanowi przyczyny odmowy.
2. **Given** źródło nie udostępnia wymaganej funkcji backupu lub nie można potwierdzić ochrony wybranego agenta, **When** administrator wykonuje preflight, **Then** wynik wskazuje niepotwierdzoną kontrolę i migracja nie może rozpocząć backupu.
3. **Given** brakuje uprawnień lub źródło jest niedostępne, **When** administrator sprawdza przygotowanie, **Then** widzi brak możliwości oceny i wskazówkę, a nie potwierdzenie zgodności.

---

### User Story 2 - Bezpieczne sprawdzenie archiwum i celu (Priority: P1)

Administrator może odtworzyć archiwum tylko wtedy, gdy jego rzeczywiste właściwości oraz możliwości celu pozwalają na bezpieczne wykonanie operacji.

**Why this priority**: Numer wersji sam nie potwierdza, że dane są autentyczne, czytelne i możliwe do odtworzenia.

**Independent Test**: Przygotować poprawne archiwum obsługiwanego profilu i warianty z nieznanym formatem, błędnym kluczem lub uszkodzoną zawartością; sprawdzić decyzję przed restore.

**Acceptance Scenarios**:

1. **Given** archiwum ma obsługiwany format i szyfrowanie, jego integralność jest potwierdzona, a cel spełnia wymagania, **When** spełnione są pozostałe warunki migracji, **Then** restore nie jest blokowany wyłącznie dlatego, że numer wersji HA nie był wcześniej wymieniony.
2. **Given** profil archiwum jest nieznany, szyfrowanie nieobsługiwane, klucz błędny lub zawartość uszkodzona, **When** administrator próbuje odtworzyć dane, **Then** restore jest zablokowany przed rozpoczęciem i wyświetla przyczynę.
3. **Given** cel ma starszą wersję niż źródło, **When** nie ma potwierdzenia bezpieczeństwa takiego odtworzenia, **Then** system blokuje restore i wskazuje wykryte wersje oraz możliwy sposób naprawy.

---

### User Story 3 - Aktualna decyzja w momencie wykonania (Priority: P1)

Administrator ma pewność, że wcześniejszy pozytywny wynik CLI nie uprawnia do wykonania operacji, jeśli od tego czasu zmieniły się dane lub środowisko.

**Why this priority**: Kontrola wykonana wcześniej może być nieaktualna albo zostać pominięta.

**Independent Test**: Po pozytywnym preflight zmienić ustawienia backupu, tożsamość archiwum lub cel i spróbować wykonać kolejny etap, także bez uruchamiania CLI.

**Acceptance Scenarios**:

1. **Given** ustawienia backupu zmieniono po preflight, **When** ma rozpocząć się backup, **Then** operator i worker ponownie sprawdzają krytyczne warunki i blokują operację, jeżeli nie są spełnione.
2. **Given** archiwum lub cel zmieniono po wcześniejszym sprawdzeniu lub zatwierdzeniu, **When** ma rozpocząć się restore, **Then** operacja nie używa nieaktualnego dowodu ani zgody i wymaga ponownego sprawdzenia oraz stosownego zatwierdzenia.
3. **Given** CLI nie zostało uruchomione albo operator został uruchomiony ponownie, **When** próbuje wykonać etap, **Then** obowiązują te same krytyczne kontrole; nieznany wynik wcześniejszej operacji nie powoduje jej automatycznego powtórzenia.
4. **Given** nie można odczytowo potwierdzić dostępności samego polecenia tworzenia backupu, ale wszystkie pozostałe wymagane kontrole przechodzą, **When** administrator widzi to ograniczenie i zatwierdza backup, **Then** operator może wysłać żądanie najwyżej raz; brak potwierdzenia nie jest przedstawiany jako sukces.
5. **Given** wynik wysłania backupu jest nieznany, **When** administrator wskaże konkretny backup ID, **Then** system ponownie odczytuje dane i kontynuuje tylko po uzyskaniu wiarygodnego powiązania z oryginalną próbą oraz wymaganych dowodów; brak ID, dwa podobne backupy lub niepełne dowody pozostawiają wynik `Unknown`.
6. **Given** wynik poprzedniej próby backupu jest nieznany, **When** administrator świadomie zatwierdzi nową próbę po ostrzeżeniu o ryzyku, **Then** jest ona odrębną operacją z nową tożsamością i świeżymi kontrolami; starych dowodów i znaczników nie wolno usuwać ani używać ponownie.

### Edge Cases

- Brak, niejednoznaczność lub nieczytelność wersji źródła albo celu: porównanie pozostaje niepotwierdzone i nie zezwala na restore.
- Wersje testowe lub niestandardowe: brak możliwości wiarygodnego porównania blokuje restore zamiast zakładać zgodność.
- Jedna kontrola jest niedostępna z powodu sieci, uprawnień lub niepełnej odpowiedzi: wynik jest nieznany, nie pozytywny.
- Format lub szyfrowanie archiwum są nowe albo błędne; klucz nie pasuje; archiwum zostało podmienione lub uszkodzone: restore pozostaje zablokowany.
- Zmiana ochrony agenta, klucza, tożsamości źródła/celu lub archiwum po zatwierdzeniu unieważnia związane z nią dowody.
- Po utracie obserwacji albo restarcie nie można ustalić skutku operacji: zachować stan nieznany i nie wykonywać jej ponownie bez jawnego rozstrzygnięcia.
- Utracona odpowiedź może nie zawierać backup ID; nazwa, czas, poprawne archiwum albo wybór użytkownika same nie dowodzą związku z próbą. Niewidoczny backup może nadal powstawać.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: System MUST oceniać możliwość migracji na podstawie wymaganych możliwości i dowodów, a nie wymagać wcześniejszego dopisania dokładnego numeru każdej nowej wersji HA.
- **FR-002**: Preflight CLI MUST sprawdzać dostępne read-only funkcje backupu źródła, wybranego agenta, jego ochronę oraz informacje niezbędne do potwierdzenia konfiguracji; dostępność samego polecenia tworzenia, której nie można potwierdzić read-only, MUST być jawnie pokazana jako `Unknown`, nie jako sukces.
- **FR-003**: Przed restore system MUST potwierdzić obsługiwany profil i strukturę archiwum, obsługiwane szyfrowanie, poprawność klucza i integralność zawartości oraz wymagane możliwości celu.
- **FR-004**: System MUST porównać wiarygodnie ustalone wersje źródła i celu; restore na starszym celu MUST być zablokowany, chyba że bezpieczeństwo danej kombinacji zostało potwierdzone.
- **FR-005**: Nieznany, nieobsługiwany, niedostępny lub niejednoznaczny wynik kontroli wymaganej dla danego etapu MUST blokować ten etap i nie może być przedstawiony jako sukces. Jedyny wyjątek dotyczy `Unknown` dostępności samego polecenia tworzenia backupu: po pokazaniu ograniczenia, jawnej zgodzie oraz przejściu wszystkich pozostałych wymaganych kontroli dopuszczalny jest jeden dispatch; stwierdzony brak polecenia blokuje etap.
- **FR-006**: CLI MUST pokazywać dla każdej wymaganej kontroli jej nazwę, wynik oraz, dla wyniku niepozytywnego, przyczynę i możliwy następny krok; kontrola archiwum, które jeszcze nie istnieje, MUST być oznaczona jako oczekująca, nie jako udana.
- **FR-007**: Operator i worker MUST niezależnie od wcześniejszego wyniku CLI ponownie sprawdzić krytyczne warunki bezpośrednio przed backupem i restore; pominięcie CLI nie może omijać tych kontroli.
- **FR-008**: Dowody i zatwierdzenia MUST pozostać powiązane z właściwą migracją, źródłem, celem, archiwum, etapem i danymi podlegającymi zatwierdzeniu; zmiana istotnych danych MUST wymagać ponownej oceny i odpowiedniej zgody.
- **FR-009**: System MUST zachować dotychczasowe bramki bezpieczeństwa, ochronę danych, izolację i oddzielne zatwierdzenia etapów; nie może ujawniać poświadczeń ani zawartości backupu w wynikach kontroli, logach lub statusie.
- **FR-010**: Po restarcie lub utracie obserwacji system MUST odtworzyć dostępne dowody; niejednoznaczny wynik operacji MUST pozostać nieznany i nie może sam w sobie uprawniać do jej ponownego wykonania.
- **FR-011**: Wcześniej obsługiwane migracje i istniejące dowody archiwum MUST pozostać obsługiwane, o ile spełniają dotychczasowe wymagania bezpieczeństwa; sposób postępowania z niezgodnymi lub niepełnymi dowodami MUST być opisany administratorowi.
- **FR-012**: Dokumentacja MUST wyjaśniać znaczenie wyników kontroli, ograniczenia sprawdzania możliwości, wymagania dotyczące wersji i archiwum oraz działania przy braku możliwości potwierdzenia bezpieczeństwa.
- **FR-013**: Przy nieznanym wyniku backupu system MUST umożliwiać wskazanie backup ID i ocenę istniejących wiarygodnych dowodów związku z oryginalną próbą. Bez wymaganych powiązań i pełnej walidacji archiwum wynik pozostaje `Unknown`, a restore jest blokowany.
- **FR-014**: Przy nieznanym wyniku backupu system MUST umożliwiać świadomą decyzję o nowej próbie po ostrzeżeniu o możliwych dwóch backupach, równoległej pracy, miejscu i retencji. Nowa próba wymaga nowej tożsamości, zgody, świeżych kontroli i osobnego one-shot; stare dowody pozostają zachowane.

### Key Entities *(include if feature involves data)*

- **Kontrola zgodności**: wymaganie, wynik, przyczyna, możliwy następny krok oraz etap, na którym wynik jest wymagany.
- **Źródło i cel migracji**: obserwowane tożsamości, wersje i możliwości związane z konkretną migracją.
- **Profil archiwum**: rozpoznane właściwości formatu, szyfrowania i integralności wraz z dowodem powiązanym z konkretnym archiwum.
- **Dowód i zatwierdzenie**: zapis wyników i decyzji odnoszących się do konkretnego etapu oraz jego aktualnych danych.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: We wszystkich testowanych przypadkach nowy numer wersji spełniający wymagane kontrole nie powoduje odmowy wyłącznie z powodu braku na liście numerów.
- **SC-002**: W 100% testowanych przypadków nieobsługiwanego formatu, błędnego klucza, uszkodzonego archiwum lub niepotwierdzonej zgodności ze starszym celem restore nie rozpoczyna się.
- **SC-003**: W 100% testów zmiany krytycznych danych po preflight lub zatwierdzeniu operacja nie wykorzystuje nieaktualnego dowodu ani zgody.
- **SC-004**: Dla 100% testowanych niepozytywnych kontroli administrator widzi nazwę kontroli, przyczynę i możliwy następny krok, bez ujawniania sekretów.
- **SC-005**: W testach migracji dla dwóch wcześniej obsługiwanych wersji oraz co najmniej jednej niewymienionej wcześniej wersji administrator może przejść pełny proces i zweryfikować odtworzone dane, gdy wszystkie wymagania są spełnione.
- **SC-006**: Co najmniej 90% uczestników testu, korzystających z dokumentacji i przygotowanego środowiska, poprawnie rozpoznaje przyczynę blokady i wskazuje następny krok bez pomocy autora rozwiązania.

## Assumptions

- Zakres obejmuje istniejącą eksperymentalną migrację do operatora; nie obejmuje migracji innych systemów ani automatycznego przełączania ruchu.
- Format archiwum i obsługiwane możliwości nadal mają jawne granice; ta funkcja nie obiecuje obsługi wszystkich przyszłych zmian HA.
- Pozytywny preflight nie gwarantuje pomyślnego restore ani poprawności wszystkich integracji i danych; wynik odtworzenia wymaga osobnej weryfikacji.
- Domyślną polityką przy braku dowodu jest blokada; wyłącznie `Unknown` dostępności polecenia tworzenia backupu podlega ograniczonemu wyjątkowi FR-005. Nie ma ogólnego obejścia bezpieczeństwa przez samą deklarację administratora.
- Administrator ma uprawnienia do odczytu informacji potrzebnych do kontroli, a właściwe środowisko i dane testowe są dostępne do walidacji.
