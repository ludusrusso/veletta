# Veletta

<img src="ui/brand/veletta-marchio.svg" alt="Veletta" width="320">

Cambia worktree. Stack e test ti seguono.

Una CLI Go per gestire più progetti Tilt sullo stesso Mac. Il comando predefinito è `vlt`. Il registro conserva l'associazione fra un identificatore breve, il checkout, il cluster Kind, la porta Tilt e le route HTTPS. La dashboard legge il registro anche quando Docker è spento.

## Installazione

```sh
make install
vlt list
vlt service install
```

Serve Go 1.24 o successivo. Il Makefile installa in `~/.local/bin`, che deve essere nel PATH. Il servizio launchd dell'utente apre la dashboard su http://127.0.0.1:17640 e riparte al login. Per chiuderlo e rimuoverlo dal login usa `vlt service uninstall`. In alternativa `vlt serve 127.0.0.1:17641` lo avvia in primo piano.

Se aggiorni da `satl` e avevi installato il servizio al login, dopo `make install` esegui `vlt service uninstall` e poi `vlt service install` per puntarlo al nuovo binario. Il registro esistente in `~/.satl` viene riutilizzato.

## Prototipo condiviso per FY e Kannon

Il comando `vlt setup` prepara il cluster kind `satl` sul Mac, con Envoy Gateway e due namespace, `fy` e `kannon`. Richiede Docker, kind, kubectl, Tilt, Portless e il proxy HTTPS locale già configurato. La prima installazione scarica il controller Envoy verificandone il checksum. Il traffico segue questo percorso:

```text
browser → Portless HTTPS → 127.0.0.1:18180 → Envoy → HTTPRoute → Service
```

Dalla radice della repo, su un Mac con i checkout originali:

```sh
make install
vlt setup
prototype/fy/prepare.py ~/develop/fy/fy-local-stack ~/develop/fy/fy-satl
prototype/kannon/prepare ~/develop/kannon/k-home/local-stack ~/develop/kannon/kannon-satl
vlt register ~/develop/fy/fy-satl
vlt register ~/develop/kannon/kannon-satl
vlt fy-proto start
vlt kannon-proto start
vlt fy-proto e2e
vlt kannon-proto smoke
```

Il profilo di ogni checkout è `satl.yaml`. Gli hostname pubblici e i backend sono dichiarati nelle `HTTPRoute` del namespace. `vlt PROJECT routes` elenca gli URL. Durante lo sviluppo il servizio dashboard aggiorna gli alias Portless dalle route accettate dal Gateway. La UI Tilt gira sul Mac e può avere un hostname dedicato tramite `tiltHostname`.

I due `prepare` creano nuove directory. Su un Mac già configurato bastano i comandi dei progetti registrati. FY usa gli URL di sviluppo abituali, quindi va avviato con lo stack FY originale spento. Kannon usa alias distinti, tra cui `https://console-proto.kannon.localhost`, per consentire l'uso simultaneo del vecchio stack.

`start` attende le risorse Tilt dichiarate nel profilo. `status --json` riporta le risorse ancora in attesa. `stop` ferma Tilt e porta a zero le repliche dei Deployment e StatefulSet del progetto, conservando PVC e numero di repliche per il riavvio. `terminate --yes` cancella il namespace e i relativi dati. Il successivo start ricrea il namespace. La dashboard resta su http://127.0.0.1:17640.

I processi Tilt usano kubeconfig distinti. Le NetworkPolicy permettono traffico fra pod dello stesso progetto, accesso al DNS e ingresso dal gateway. Le route applicative appartengono al namespace del progetto. Ogni listener Envoy accetta route dal namespace assegnato. Gli script Tilt girano come utente macOS e richiedono checkout fidati. In questa versione il bootstrap prevede esplicitamente FY e Kannon.

## Cambiare worktree

`use` elenca i repository del progetto, i checkout attivi e le risorse Tilt che li usano. Un cambio vale per tutte le risorse di quel repository. Per esempio, la console Kannon e il suo container di inizializzazione usano entrambi il checkout di `kannon-ui`.

```sh
vlt kannon-proto use
vlt kannon-proto use kannon-ui ~/worktrees/kannon-ui-feature && vlt kannon-proto smoke
vlt kannon-proto use kannon-ui --default
```

Con lo stack acceso, Tilt rilegge la selezione e usa direttamente i file del worktree, incluse le modifiche locali. La CLI attende le risorse indicate. Con lo stack spento salva la scelta per il prossimo avvio. Se il deploy fallisce, il percorso resta selezionato per poter correggere il checkout o tornare a `--default`.

Nel profilo `satl.yaml`, ogni voce di `repositories` contiene `path` (il checkout predefinito), `resources` (nomi delle risorse Tilt interessate) e un eventuale `marker` (file atteso nel checkout). Il Tiltfile legge quei percorsi applicando le selezioni locali di `satl-repositories.yaml`. I comandi del profilo ricevono il percorso effettivo in variabili come `SATL_REPO_KANNON_UI` e `SATL_REPO_WWW`.

## Registrare un progetto con cluster dedicato

La CLI legge il profilo YAML alla registrazione. Accetta anche profili JSON. Il checkout deve contenere un Tiltfile. Il percorso `root` è relativo al profilo, oppure passa un percorso esplicito come secondo argomento di `register`. Il registro e lo stato privato sono in `~/.satl`; imposta `SATL_HOME` per isolarli.

Per fornire a Kind porte esposte, mount o una topologia personalizzata, indica nel profilo un file `kindConfig` relativo al checkout.

Un nuovo progetto usa il ciclo di vita incluso e può aggiungere comandi passando l'eseguibile e i suoi argomenti. L'esecuzione parte dalla radice del checkout. Ogni progetto deve avere un cluster e una porta Tilt distinti. Un esempio completo si trova in [examples/native](examples/native).

```sh
vlt register examples/native
vlt demo start
vlt demo status --json
vlt demo e2e
vlt demo stop
```

L'esempio richiede Docker, Kind, Tilt, Python 3 e Portless con il proxy HTTPS attivo e la sua CA attendibile. Il Tiltfile crea un namespace nel cluster e avvia un piccolo server HTTP locale. La route HTTPS inoltra le richieste a quel server. `start` attende l'API Tilt. La disponibilità delle singole risorse dipende dal Tiltfile, quindi il comando e2e può essere ripetuto quando il server è pronto.

`stop` ferma Tilt e sospende i nodi Kind conservando i volumi. `start` li riavvia. `terminate --yes` elimina il cluster. I nomi `start`, `stop`, `status` e `terminate` sono riservati a Veletta in tutti i profili. Le vecchie registrazioni che ridefiniscono uno di questi comandi sono disattivate. Per riutilizzare un identificatore, registra un profilo nativo con quel nome.

## Aggiungere un sottodominio nei profili con cluster dedicato

```sh
vlt demo route preview 18791
```

La stessa operazione è disponibile nella scheda progetto della dashboard. Pubblica subito https://preview.demo.localhost tramite Portless, salva la route e la ripristina al prossimo start. Il servizio a monte deve ascoltare sulla porta locale indicata. I link di un profilo sotto `links` aprono gli indirizzi HTTPS già gestiti dal progetto. I comandi in `commands` sono eseguiti dalla CLI e mostrano direttamente output, errori e codice di uscita agli agenti.
