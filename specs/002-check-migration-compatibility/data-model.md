# Model danych: zgodność migracji

## Obserwacja możliwości

Kontrola ma stabilny ID, etap, wynik `Pass` / `Fail` / `Unknown`, bezpieczny reason i remediation oraz tożsamość obserwowanego źródła lub celu. Brak archiwum przed backupem to `Unknown` z powodem oczekiwania, nigdy `Pass`; gotowość jest liczona tylko z kontroli wymaganych dla bieżącego etapu. Dane źródłowe, sekrety i nieprzetworzone odpowiedzi HA nie trafiają do statusu.

Jedynie odczytowo niepotwierdzona dostępność samego polecenia tworzenia backupu może pozostać `Unknown` przy dopuszczeniu jednej jawnie zatwierdzonej próby. Nie zmienia to wyniku kontroli ani wymogu przejścia innych warunków.

## Wersja i zgodność kierunku

Źródłem wersji jest wiarygodna obserwacja HA potwierdzona metadanymi archiwum; cel ma wersję deklarowaną w przypiętym zasobie i dowód rzeczywiście uruchomionego obrazu / procesu tam, gdzie jest dostępny. Nie można zastąpić nieobserwowanej wartości deklaracją lub `latest`. Przyjąć normalizowaną stabilną wersję `YYYY.M.P`; prerelease, nieparsowalne i nieporównywalne wartości blokują operację w tej iteracji. Dla tej iteracji cel starszy niż źródło jest blokowany, bez override; sama kolejność nie dowodzi zgodności.

## Zweryfikowany profil archiwum

Profil określa rozpoznany format zewnętrzny, wersję metadanych, typ i wersję szyfrowania oraz walidator struktury. Decyzja wynika z faktycznych bajtów, po pełnym uwierzytelnieniu szyfrowanej zawartości i sprawdzeniu struktury w istniejących limitach. Wiąże digest ciphertextu, rozmiar, UID PVC i descriptor, UID/wersję klucza, tożsamość i wynik źródła oraz wersję źródła z metadanych zgodną z wiarygodnym dowodem źródła. Nieznany format lub niezgodność jest blokadą. Wartość profilu nie jest generowana z niezweryfikowanego numeru HA.

## Dowód, zgoda i cykl życia

Trwałe dowody zapisane przez operatora pozostają związane z UID operacji, request/stage, tożsamościami źródła i celu, wersją i zakresem backupu, credential references, digestem archiwum oraz wynikiem walidacji. Zmiana któregokolwiek wymagającego zgody wiązania unieważnia stary wynik i wymaga aktualnej oceny i odpowiedniej zgody. Status jest projekcją, nie jedynym trwałym dowodem. Kolejność: przygotowanie → zatwierdzenie backupu → niezależny świeży gate → jednorazowy dispatch → walidacja archiwum → zatwierdzenie restore → świeży gate → jednorazowy restore → weryfikacja. Przy nieznanym wyniku brak automatycznego ponowienia.

Odzyskanie wskazanego backupu wymaga wiarygodnego powiązania z pierwotnym requestem i pełnej walidacji; samo ID lub nazwa nie stanowią dowodu. Ścieżka B wymaga oryginalnego receipt `Accepted` ze zgodnym ID, requestem i UID oraz przypiętymi danymi; `ObservationRequested` jest wyłącznie żądaniem odczytu. W ścieżce A osobna operacja ma własny UID, `retryOf` związany ze starym requestem, osobną zgodę `retry-risk`, świeże zgody backupu, odrębne zasoby archiwum i własny jednorazowy znacznik. Stare dowody pozostają bez zmian. Usunięcie starej operacji może spowodować garbage collection jej obiektów i nie jest częścią procedury.

## Kompatybilność istniejących dowodów

Odczyt historycznych identyfikatorów profili 2026.11.0 i 2026.12.2 jest dopuszczalny jedynie, jeśli utrzymane są wszystkie dotychczasowe dowody, spójność metadanych, integralność i powiązania. Nowe dowody mają wersjonowany profil formatu niezależny od numeru HA; brak wymaganej informacji oznacza oczekiwanie/blokadę, nie migrację w ciemno. Nie modyfikować niezmiennych dowodów ani istniejących request ID in-place.
