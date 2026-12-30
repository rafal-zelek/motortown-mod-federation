// The prototype's dictionary (the UX specification's string table), then the
// texts for states that the prototype does not draw. {app} is the program that
// shows the page.
export const strings = {
  "mods.title": { en: "Mods", pl: "Mody" },
  "mods.back": { en: "Back", pl: "Wstecz" },
  "mods.add": { en: "Add repository", pl: "Dodaj repozytorium" },
  "mods.checked": { en: "Checked {when}", pl: "Sprawdzono {when}" },
  "mods.checking": {
    en: "Checking for new versions…",
    pl: "Sprawdzam nowe wersje…",
  },
  "mods.check": { en: "Check for updates", pl: "Sprawdź aktualizacje" },
  "mods.justnow": { en: "just now", pl: "przed chwilą" },
  "mods.offline": {
    en: "You’re offline. This list was saved {when}. Installed mods keep working.",
    pl: "Brak internetu. Ta lista została zapisana {when}. Zainstalowane mody działają dalej.",
  },
  "mods.empty.h": {
    en: "No repositories yet",
    pl: "Nie masz jeszcze repozytoriów",
  },
  "mods.empty.p": {
    en: "Mod authors share their mods on GitHub. Paste a link to see what they offer. Nothing is installed until you click Install.",
    pl: "Autorzy udostępniają mody na GitHubie. Wklej link, aby zobaczyć, co oferują. Nic się nie zainstaluje, dopóki nie klikniesz Zainstaluj.",
  },
  "mods.empty.restore": {
    en: "Bring back {app}’s own mods",
    pl: "Przywróć mody {app}",
  },
  "mods.more.h": {
    en: "Got a link from a mod author?",
    pl: "Masz link od autora moda?",
  },
  "mods.more.p": {
    en: "Add their GitHub repository to see their mods here.",
    pl: "Dodaj jego repozytorium z GitHuba, a zobaczysz tu jego mody.",
  },
  "mods.about": { en: "About mods and your account", pl: "Mody a Twoje konto" },
  "mods.orphans": {
    en: "Installed, repository removed",
    pl: "Zainstalowane, repozytorium usunięte",
  },
  "mods.orphan.note": {
    en: "{app} no longer checks for new versions of these mods.",
    pl: "{app} nie sprawdza już nowych wersji tych modów.",
  },
  "mods.broken": {
    en: "The last install didn’t finish.",
    pl: "Ostatnia instalacja nie została dokończona.",
  },
  "mods.broken.p": {
    en: "{name} may be missing files. Repair it before you start the game.",
    pl: "{name} może nie mieć wszystkich plików. Napraw go, zanim uruchomisz grę.",
  },
  "repo.remove": {
    en: "Remove repository {name}",
    pl: "Usuń repozytorium {name}",
  },
  "repo.gone": {
    en: "We can no longer open this repository. It may be deleted, renamed or private. Installed mods keep working, but won’t get updates.",
    pl: "Nie możemy już otworzyć tego repozytorium. Mogło zostać usunięte, zmienić nazwę albo stać się prywatne. Zainstalowane mody działają dalej, ale nie dostaną aktualizacji.",
  },
  "st.installed": { en: "Installed", pl: "Zainstalowany" },
  "st.update": { en: "Update available", pl: "Jest aktualizacja" },
  "st.broken": { en: "Needs repair", pl: "Wymaga naprawy" },
  "st.blocked": { en: "Can’t be installed", pl: "Nie można zainstalować" },
  "st.none": { en: "Not installed", pl: "Niezainstalowany" },
  "mod.version": { en: "Version {v}", pl: "Wersja {v}" },
  "mod.vchange": { en: "{a} → {b}", pl: "{a} → {b}" },
  "mod.by": { en: "from {repo}", pl: "z {repo}" },
  "mod.gameChanged": {
    en: "The game was updated after you installed this mod. If the game misbehaves, remove the mod or wait for an update.",
    pl: "Gra została zaktualizowana po zainstalowaniu tego moda. Jeśli gra działa źle, usuń mod albo poczekaj na aktualizację.",
  },
  "mod.updateBlocked": {
    en: "Version {v} can’t be installed. You still have {old}.",
    pl: "Wersji {v} nie można zainstalować. Nadal masz {old}.",
  },
  "act.install": { en: "Install", pl: "Zainstaluj" },
  "act.update": { en: "Update", pl: "Aktualizuj" },
  "act.updateTo": { en: "Update to {v}", pl: "Aktualizuj do {v}" },
  "act.remove": { en: "Remove", pl: "Usuń" },
  "act.repair": { en: "Repair", pl: "Napraw" },
  "act.details": { en: "Details", pl: "Szczegóły" },
  "act.why": { en: "See why", pl: "Zobacz dlaczego" },
  "act.cancel": { en: "Cancel", pl: "Anuluj" },
  "act.close": { en: "Close", pl: "Zamknij" },
  "act.done": { en: "Done", pl: "Gotowe" },
  "act.retry": { en: "Try again", pl: "Spróbuj ponownie" },
  "act.recheck": { en: "Check again", pl: "Sprawdź ponownie" },
  "act.continue": { en: "Continue", pl: "Kontynuuj" },
  "act.all": { en: "Install all", pl: "Zainstaluj wszystkie" },
  "act.anyway": { en: "Install anyway", pl: "Zainstaluj mimo to" },
  "act.folder": { en: "Open folder", pl: "Otwórz folder" },
  "act.report": {
    en: "Open the VirusTotal report",
    pl: "Otwórz raport VirusTotal",
  },
  "act.github": { en: "Open on GitHub", pl: "Otwórz na GitHubie" },
  "add.title": { en: "Add repository", pl: "Dodaj repozytorium" },
  "add.label": { en: "GitHub link", pl: "Link do GitHuba" },
  "add.hint": {
    en: "Only add authors you trust. Adding a repository installs nothing.",
    pl: "Dodawaj tylko autorów, którym ufasz. Samo dodanie niczego nie instaluje.",
  },
  "add.go": { en: "Add", pl: "Dodaj" },
  "add.loading": {
    en: "Looking for mods in {repo}…",
    pl: "Szukam modów w {repo}…",
  },
  "add.ok": {
    en: "{name} added. Nothing is installed yet.",
    pl: "Dodano {name}. Nic jeszcze nie zainstalowano.",
  },
  "add.e.invalid": {
    en: "That’s not a link to a GitHub repository. It should look like github.com/author/repository.",
    pl: "To nie jest link do repozytorium na GitHubie. Powinien wyglądać tak: github.com/autor/repozytorium.",
  },
  "add.e.notfound": {
    en: "We can’t find mods in {repo}. The repository doesn’t exist, is private, or the author hasn’t published a mod catalog.",
    pl: "Nie znaleźliśmy modów w {repo}. Repozytorium nie istnieje, jest prywatne albo autor nie opublikował katalogu modów.",
  },
  "add.e.server": {
    en: "{repo} only has mods for dedicated servers. There’s nothing to install in your game.",
    pl: "W {repo} są tylko mody na serwery dedykowane. Nie ma tu nic do zainstalowania w Twojej grze.",
  },
  "add.e.badcatalog": {
    en: "We found a mod catalog in {repo}, but it has an error. Only the author can fix it.",
    pl: "W {repo} jest katalog modów, ale zawiera błąd. Może go poprawić tylko autor.",
  },
  "add.e.newer": {
    en: "The mod catalog in {repo} needs a newer {app}. Update {app} and try again.",
    pl: "Katalog modów w {repo} wymaga nowszego {app}. Zaktualizuj {app} i spróbuj ponownie.",
  },
  "add.e.dup": {
    en: "You’ve already added this repository.",
    pl: "To repozytorium jest już na liście.",
  },
  "add.e.offline": {
    en: "We can’t reach GitHub. Check your internet connection and try again.",
    pl: "Nie możemy połączyć się z GitHubem. Sprawdź internet i spróbuj ponownie.",
  },
  "pg.shots": { en: "Screenshots", pl: "Zrzuty ekranu" },
  "pg.shot": {
    en: "Screenshot {n} of {m}: {cap}",
    pl: "Zrzut {n} z {m}: {cap}",
  },
  "pg.enlarge": { en: "Enlarge", pl: "Powiększ" },
  "pg.prev": { en: "Previous screenshot", pl: "Poprzedni zrzut" },
  "pg.next": { en: "Next screenshot", pl: "Następny zrzut" },
  "pg.about": { en: "About this mod", pl: "O modzie" },
  "pg.changes": { en: "What it changes in the game", pl: "Co zmienia w grze" },
  "pg.homepage": { en: "Mod page on GitHub", pl: "Strona moda na GitHubie" },
  "pg.author": {
    en: "The description, screenshots and version notes come from the author.",
    pl: "Opis, zrzuty ekranu i informacje o wersjach pochodzą od autora.",
  },
  "pg.history": { en: "Versions", pl: "Wersje" },
  "pg.latest": { en: "Latest", pl: "Najnowsza" },
  "pg.yours": { en: "Your version", pl: "Twoja wersja" },
  "pg.builds": { en: "Tested game versions", pl: "Sprawdzone wersje gry" },
  "pg.build.yes": {
    en: "The author tested it on your version, {b}.",
    pl: "Autor sprawdził go na Twojej wersji {b}.",
  },
  "pg.build.no": {
    en: "Nobody has confirmed it on your version yet.",
    pl: "Nikt jeszcze nie potwierdził, że działa na Twojej wersji.",
  },
  "pg.rights": {
    en: "What it can do on your PC",
    pl: "Co może zrobić na Twoim komputerze",
  },
  "pg.rights.full": {
    en: "It runs inside the game and can do anything the game can do. {app} can’t limit it.",
    pl: "Działa wewnątrz gry i może wszystko to, co sama gra. {app} nie może go ograniczyć.",
  },
  "pg.rights.native": {
    en: "It includes Windows program code (such as a DLL), not only scripts.",
    pl: "Zawiera kod programu dla Windows (np. DLL), nie tylko skrypty.",
  },
  "pg.rights.lua": {
    en: "It contains only scripts and data, no Windows program code (such as a DLL).",
    pl: "Zawiera tylko skrypty i dane, bez kodu programu dla Windows (np. DLL).",
  },
  "pg.rights.loader": {
    en: "It uses UE4SS, a mod loader. {app} installs it with your first mod and removes it with the last one.",
    pl: "Korzysta z UE4SS, programu wczytującego mody. {app} instaluje go z pierwszym modem i usuwa z ostatnim.",
  },
  "tr.title": { en: "Where it comes from", pl: "Skąd pochodzi" },
  "tr.att.ok": {
    en: "Published from {repo} through GitHub Actions",
    pl: "Opublikowany z {repo} przez GitHub Actions",
  },
  "tr.att.ok.p": {
    en: "GitHub confirms this file was published by that repository’s release workflow. This tells you who published it, not whether it’s safe.",
    pl: "GitHub potwierdza, że ten plik opublikował workflow wydania tego repozytorium. To mówi, kto go opublikował, a nie czy jest bezpieczny.",
  },
  "tr.att.bad": {
    en: "GitHub doesn’t confirm where this file comes from",
    pl: "GitHub nie potwierdza, skąd pochodzi ten plik",
  },
  "tr.att.bad.p": {
    en: "{app} won’t install it.",
    pl: "{app} go nie zainstaluje.",
  },
  "tr.vt.clean": {
    en: "VirusTotal: 0 of {m} scanners flag it",
    pl: "VirusTotal: 0 z {m} skanerów zgłasza problem",
  },
  "tr.vt.clean.p": {
    en: "Scanned {d}. A clean result is a good sign, not a guarantee.",
    pl: "Skan z {d}. Czysty wynik to dobry znak, ale nie gwarancja.",
  },
  "tr.vt.found": {
    en: "VirusTotal: {n} of {m} scanners flag it",
    pl: "VirusTotal: {n} z {m} skanerów zgłasza problem",
  },
  "tr.vt.found.p": {
    en: "Scanned {d}. Read the report before you decide.",
    pl: "Skan z {d}. Przeczytaj raport, zanim zdecydujesz.",
  },
  "tr.vt.none": { en: "Not scanned by VirusTotal", pl: "Bez skanu VirusTotal" },
  "tr.vt.none.p": {
    en: "Nobody has checked this file for viruses.",
    pl: "Nikt nie sprawdził tego pliku pod kątem wirusów.",
  },
  "tr.vt.accepted": {
    en: "You accepted this for version {v}.",
    pl: "Zaakceptowano dla wersji {v}.",
  },
  "tr.tech": { en: "Technical details", pl: "Szczegóły techniczne" },
  "tr.later": {
    en: "When you click Install, we check who published this file and whether scanners flag it. If something’s wrong, nothing gets installed.",
    pl: "Po kliknięciu Zainstaluj sprawdzimy, kto opublikował ten plik i czy skanery coś zgłaszają. Jeśli coś się nie zgadza, nic się nie zainstaluje.",
  },
  "tr.offline": {
    en: "We’ll check this when you’re online.",
    pl: "Sprawdzimy to, gdy będzie internet.",
  },
  "nt.title": {
    en: "Before your first mod",
    pl: "Zanim zainstalujesz pierwszy mod",
  },
  "nt.p1": {
    en: "Mods run with the same rights as the game. Install only from authors you trust.",
    pl: "Mody działają z takimi samymi prawami jak gra. Instaluj tylko od autorów, którym ufasz.",
  },
  "nt.p2": {
    en: "The game may record which mods you use. Its privacy policy says mod checksums can be saved with your account to detect cheat mods.",
    pl: "Gra może zapisywać, jakich modów używasz. Według jej polityki prywatności sumy kontrolne modów mogą być zapisane przy Twoim koncie, żeby wykrywać mody do oszukiwania.",
  },
  "nt.p3": {
    en: "We don’t know how the game’s developer treats any particular mod, so we can’t promise it’s risk-free for your account.",
    pl: "Nie wiemy, jak twórcy gry traktują konkretne mody, więc nie możemy obiecać, że nic nie grozi Twojemu kontu.",
  },
  "nt.once": {
    en: "We’ll show this only once. You can find it later at the bottom of Mods.",
    pl: "Pokażemy to tylko raz. Później znajdziesz to na dole ekranu Mody.",
  },
  "nt.ok": { en: "I understand, continue", pl: "Rozumiem, dalej" },
  "nt.no": { en: "Not now", pl: "Nie teraz" },
  "fl.install": { en: "Installing {name}", pl: "Instalowanie: {name}" },
  "fl.update": { en: "Updating {name}", pl: "Aktualizowanie: {name}" },
  "fl.remove": { en: "Removing {name}", pl: "Usuwanie: {name}" },
  "fl.repair": { en: "Repairing {name}", pl: "Naprawianie: {name}" },
  "fl.s.check": { en: "Check your game", pl: "Sprawdzenie gry" },
  "fl.s.download": { en: "Download", pl: "Pobieranie" },
  "fl.s.verify": { en: "Check the file", pl: "Sprawdzenie pliku" },
  "fl.s.install": { en: "Install", pl: "Instalacja" },
  "fl.s.remove": { en: "Remove files", pl: "Usuwanie plików" },
  "fl.s.repair": { en: "Restore files", pl: "Przywracanie plików" },
  "fl.wait": {
    en: "Keep {app} open. This takes a few seconds.",
    pl: "Nie zamykaj {app}. To potrwa kilka sekund.",
  },
  "fl.pct": { en: "{a} of {b} MB", pl: "{a} z {b} MB" },
  "fl.ok.install": {
    en: "{name} {v} is installed. Start Motor Town when you’re ready.",
    pl: "{name} {v} jest zainstalowany. Uruchom Motor Town, kiedy chcesz.",
  },
  "fl.ok.update": {
    en: "{name} is now on version {v}. Start Motor Town when you’re ready.",
    pl: "{name} ma teraz wersję {v}. Uruchom Motor Town, kiedy chcesz.",
  },
  "fl.ok.remove": {
    en: "{name} is removed. Its saved data stays in case you install it again.",
    pl: "{name} został usunięty. Jego zapisane dane zostają na wypadek ponownej instalacji.",
  },
  "fl.ok.repair": {
    en: "{name} {v} is complete again. You can start the game.",
    pl: "{name} {v} jest znowu kompletny. Możesz uruchomić grę.",
  },
  "bl.game.h": {
    en: "Close Motor Town first",
    pl: "Najpierw zamknij Motor Town",
  },
  "bl.game.p": {
    en: "Mods can’t be changed while the game is running. Save your progress and exit the game.",
    pl: "Nie można zmieniać modów, gdy gra działa. Zapisz postęp i wyjdź z gry.",
  },
  "bl.closed.h": {
    en: "Motor Town is closed",
    pl: "Motor Town jest zamknięte",
  },
  "bl.closed.p": {
    en: "You can continue now.",
    pl: "Możesz teraz kontynuować.",
  },
  "bl.also.h": {
    en: "Other mods come with {name}",
    pl: "Razem z {name} zainstalują się inne mody",
  },
  "bl.also.item": {
    en: "Also installs: {name} {v} from {repo}",
    pl: "Zainstaluje też: {name} {v} z {repo}",
  },
  "bl.also.p": {
    en: "{name} needs them, and they run with the same rights as the game. Check that you trust each repository. Nothing is installed yet.",
    pl: "{name} ich potrzebuje, a działają z tymi samymi uprawnieniami co gra. Sprawdź, czy ufasz każdemu repozytorium. Nic jeszcze nie zainstalowano.",
  },
  "bl.build.h": {
    en: "We don’t know your game version",
    pl: "Nie znamy Twojej wersji gry",
  },
  "bl.build.untested": {
    en: "The author has not tested {name} on your version of the game. It may not work or may crash the game. You can remove it at any time.",
    pl: "Autor nie sprawdził {name} na Twojej wersji gry. Może nie działać albo powodować awarie gry. Możesz go w każdej chwili usunąć.",
  },
  "bl.build.p": {
    en: "The game was probably updated recently. {name} was tested on {b}. On your version it may not work or may crash the game. You can remove it at any time.",
    pl: "Gra prawdopodobnie została niedawno zaktualizowana. {name} sprawdzono na {b}. Na Twojej wersji może nie działać albo powodować awarie gry. Możesz go w każdej chwili usunąć.",
  },
  "bl.loader.h": {
    en: "Another mod loader is already installed",
    pl: "Gra ma już inny program wczytujący mody",
  },
  "bl.loader.p": {
    en: "These files in the game folder weren’t installed by {app}, so we won’t touch them. Move them out of the game folder, then check again. Mods that use them will stop working.",
    pl: "Tych plików w folderze gry nie zainstalował {app}, więc ich nie ruszymy. Przenieś je poza folder gry i sprawdź ponownie. Mody, które z nich korzystają, przestaną działać.",
  },
  "bl.offline.h": { en: "No internet connection", pl: "Brak internetu" },
  "bl.offline.p": {
    en: "We can’t reach GitHub. Nothing was changed.",
    pl: "Nie możemy połączyć się z GitHubem. Nic nie zostało zmienione.",
  },
  "bl.download.h": {
    en: "The download stopped",
    pl: "Pobieranie zostało przerwane",
  },
  "bl.download.p": {
    en: "GitHub didn’t send the whole file. Nothing was changed.",
    pl: "GitHub nie przesłał całego pliku. Nic nie zostało zmienione.",
  },
  "bl.missing.h": {
    en: "This version isn’t on GitHub",
    pl: "Tej wersji nie ma na GitHubie",
  },
  "bl.missing.p": {
    en: "GitHub has no file to download for it. The author may not have published it yet, or has removed it. Nothing was changed.",
    pl: "GitHub nie ma pliku do pobrania. Autor mógł jej jeszcze nie opublikować albo ją usunął. Nic nie zostało zmienione.",
  },
  "bl.vt.h": {
    en: "{n} of {m} scanners flag this file",
    pl: "{n} z {m} skanerów zgłasza problem z tym plikiem",
  },
  "bl.vt.p": {
    en: "It may be a false alarm, or a harmful file. Read the report and ask the author if you’re not sure. Nothing is installed yet.",
    pl: "To może być fałszywy alarm albo szkodliwy plik. Przeczytaj raport, a w razie wątpliwości zapytaj autora. Nic jeszcze nie zainstalowano.",
  },
  "bl.vt.accept": {
    en: "I’ve read the report and accept this result for {name} {v}, this file only.",
    pl: "Znam raport i akceptuję ten wynik dla {name} {v}, tylko dla tego pliku.",
  },
  "bl.noscan.h": {
    en: "Nobody has scanned this file",
    pl: "Nikt nie przeskanował tego pliku",
  },
  "bl.noscan.p": {
    en: "The author published it without a VirusTotal result, so we can’t tell you if any scanner flags it. You can ask the author to add a scan. Nothing is installed yet.",
    pl: "Autor opublikował go bez wyniku VirusTotal, więc nie wiemy, czy jakiś skaner zgłasza problem. Możesz poprosić autora o skan. Nic jeszcze nie zainstalowano.",
  },
  "bl.noscan.accept": {
    en: "I accept {name} {v} without a scan, this file only.",
    pl: "Akceptuję {name} {v} bez skanu, tylko ten plik.",
  },
  "bl.attMissing.h": {
    en: "We can’t tell who published this file",
    pl: "Nie wiemy, kto opublikował ten plik",
  },
  "bl.attMissing.p": {
    en: "The release has no confirmation from GitHub. {app} doesn’t install such files, and you can’t skip this check. The author needs to publish the mod again with the Mod Federation release workflow.",
    pl: "Tego wydania nie potwierdza GitHub. {app} nie instaluje takich plików i nie da się tego pominąć. Autor musi opublikować mod ponownie przez workflow Mod Federation.",
  },
  "bl.attInvalid.h": {
    en: "This isn’t the file the repository published",
    pl: "To nie jest plik opublikowany przez to repozytorium",
  },
  "bl.attInvalid.p": {
    en: "It was changed after it was published, or it comes from another repository. We deleted the download. You can’t skip this check. Please tell the author.",
    pl: "Został zmieniony po opublikowaniu albo pochodzi z innego repozytorium. Usunęliśmy pobrany plik. Nie da się tego pominąć. Daj znać autorowi.",
  },
  "bl.mismatch.h": {
    en: "The author’s catalog doesn’t match the release",
    pl: "Katalog autora nie zgadza się z wydaniem",
  },
  "bl.mismatch.p": {
    en: "The catalog promises {name} {v}, but the release contains something else. Nothing was installed. Please tell the author.",
    pl: "Katalog zapowiada {name} {v}, ale wydanie zawiera coś innego. Nic nie zainstalowano. Daj znać autorowi.",
  },
  "bl.replaced.h": {
    en: "This release was replaced",
    pl: "To wydanie zostało podmienione",
  },
  "bl.replaced.p": {
    en: "The author published different files under the same version {v}. {app} won’t install them. Please tell the author.",
    pl: "Autor opublikował inne pliki pod tą samą wersją {v}. {app} ich nie zainstaluje. Daj znać autorowi.",
  },
  "bl.interrupted.h": {
    en: "The install didn’t finish",
    pl: "Instalacja nie została dokończona",
  },
  "bl.interrupted.p": {
    en: "{app} or the PC was closed in the middle. {name} may be missing files, so repair it before you start the game.",
    pl: "{app} albo komputer został wyłączony w trakcie. {name} może nie mieć wszystkich plików, więc napraw go, zanim uruchomisz grę.",
  },
  "bl.keep": {
    en: "Your version {v} stays as it is.",
    pl: "Twoja wersja {v} zostaje bez zmian.",
  },
  "rm.mod.h": { en: "Remove {name}?", pl: "Usunąć {name}?" },
  "rm.mod.p": {
    en: "The mod’s files are removed from the game folder. Its saved data stays.",
    pl: "Pliki moda znikną z folderu gry. Jego zapisane dane zostaną.",
  },
  "rm.repo.h": { en: "Remove {name}?", pl: "Usunąć {name}?" },
  "rm.repo.p0": {
    en: "Its mods disappear from the list. None of them is installed.",
    pl: "Jego mody znikną z listy. Żaden z nich nie jest zainstalowany.",
  },
  "rm.repo.p": {
    en: "Its mods disappear from the list. Installed mods stay in the game and keep working, but you won’t see new versions.",
    pl: "Jego mody znikną z listy. Zainstalowane zostaną w grze i będą działać, ale nie zobaczysz nowych wersji.",
  },
  "rm.repo.also": {
    en: "Also remove from the game: {names}",
    pl: "Usuń też z gry: {names}",
  },
  "rm.repo.go": { en: "Remove repository", pl: "Usuń repozytorium" },
  "rm.repo.ok": {
    en: "{name} removed from the list.",
    pl: "Usunięto {name} z listy.",
  },
  "bl.vt.more": { en: "and {n} more", pl: "i jeszcze {n}" },
  "fl.now.check": { en: "Checking your game…", pl: "Sprawdzam grę…" },
  "fl.now.download": { en: "Downloading the file…", pl: "Pobieram plik…" },
  "fl.now.verify": {
    en: "Checking who published the file…",
    pl: "Sprawdzam, kto opublikował plik…",
  },
  "mods.loading": { en: "Loading mods…", pl: "Wczytuję mody…" },
  "mods.loadError": {
    en: "Could not load mods.",
    pl: "Nie udało się wczytać modów.",
  },
  "err.generic": {
    en: "Something went wrong. Try again.",
    pl: "Coś poszło nie tak. Spróbuj ponownie.",
  },
  "bl.failed.h": { en: "Couldn’t finish", pl: "Nie udało się dokończyć" },
  "bl.changed.h": {
    en: "These files were changed",
    pl: "Te pliki zostały zmienione",
  },
  "bl.changed.p": {
    en: "{app} won’t overwrite files that were changed after installing. Move them out of the game folder, then try again.",
    pl: "{app} nie nadpisze plików zmienionych po instalacji. Przenieś je poza folder gry i spróbuj ponownie.",
  },
} as const;
