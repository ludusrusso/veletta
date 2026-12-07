# satl

Una CLI Go per gestire più progetti Tilt sullo stesso Mac. Da terminale si usa `satl`. La dashboard si chiama **stack@localhost**. Il registro conserva l'associazione fra un identificatore breve, il checkout, il cluster Kind, la porta Tilt e le route HTTPS. La dashboard legge il registro anche quando Docker è spento.

## Installazione

```sh
make install
satl list
satl service install
```

Serve Go 1.24 o successivo. Il Makefile installa in `~/.local/bin`, che deve essere nel PATH. Il servizio launchd dell'utente apre la dashboard su http://127.0.0.1:17640 e riparte al login. Per chiuderlo e rimuoverlo dal login usa `satl service uninstall`. In alternativa `satl serve 127.0.0.1:17641` lo avvia in primo piano.

## Registrare un progetto

Per FY, RedCarbon e Kannon vedi [i profili e le loro differenze](examples/README.md). La CLI legge il JSON alla registrazione. Il checkout deve contenere un Tiltfile. Il percorso `root` è relativo al profilo, oppure passa un percorso esplicito come secondo argomento di `register`. Il registro e lo stato privato sono in `~/.satl`; imposta `SATL_HOME` per isolarli.

Per fornire a Kind porte esposte, mount o una topologia personalizzata, indica nel profilo un file `kindConfig` relativo al checkout.

Un nuovo progetto usa il ciclo di vita incluso e può aggiungere comandi passando l'eseguibile e i suoi argomenti. L'esecuzione parte dalla radice del checkout. Ogni progetto deve avere un cluster e una porta Tilt distinti. Un esempio completo si trova in [examples/native](examples/native).

```sh
satl register examples/native/satl.json
satl demo start
satl demo status --json
satl demo e2e
satl demo stop
```

L'esempio richiede Docker, Kind, Tilt, Python 3 e Portless con il proxy HTTPS attivo e la sua CA attendibile. Il Tiltfile crea un namespace nel cluster e avvia un piccolo server HTTP locale. La route HTTPS inoltra le richieste a quel server. `start` attende l'API Tilt. La disponibilità delle singole risorse dipende dal Tiltfile, quindi il comando e2e può essere ripetuto quando il server è pronto.

`stop` ferma Tilt e sospende i nodi Kind conservando i volumi. `start` li riavvia. `terminate --yes` elimina il cluster. Per i profili esistenti queste operazioni eseguono i comandi dichiarati dal progetto, inclusi i loro controlli di appartenenza e readiness.

## Aggiungere un sottodominio

```sh
satl demo route preview 18791
```

La stessa operazione è disponibile nella scheda progetto della dashboard. Pubblica subito https://preview.demo.localhost tramite Portless, salva la route e la ripristina al prossimo start. Il servizio a monte deve ascoltare sulla porta locale indicata. I link di un profilo sotto `links` aprono gli indirizzi HTTPS già gestiti dal progetto. I comandi in `commands` sono eseguiti dalla CLI e mostrano direttamente output, errori e codice di uscita agli agenti.
