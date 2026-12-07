# Registrare uno stack esistente

Dalla radice di questo progetto, passa il profilo e il checkout che contiene il Tiltfile.

```sh
satl register examples/fy.json ~/develop/fy/fy-local-stack
satl register examples/rc.json ~/develop/redcarbon/rc-local-stack
satl register examples/kannon.json ~/develop/kannon/k-home/local-stack
satl fy start --wait
satl fy status --json
satl fy e2e
satl fy stop
```

| Progetto | Cluster Kind | Porta Tilt | HTTPS esistente | Verifica funzionale |
|---|---|---:|---|---|
| FY | fy-local-stack | 10351 | fy.localhost con site, Tilt, mail e mock su route dedicate | `satl fy e2e` avvia la suite Playwright di FY |
| RedCarbon | rc-local-stack | 10350 | *.redcarbon.localhost via gateway, con Tilt su una route dedicata | `satl rc e2e` esegue scripts/e2e.sh |
| Kannon | kannon-local | 10451 | app.kannon.localhost, api.kannon.localhost e tilt.kannon.localhost | `satl kannon smoke` verifica il dominio di seed e il login della console |

## Come funzionano i profili

I tre profili collegano il ciclo di vita esistente a `satl`. FY e RedCarbon richiedono rispettivamente `fyls` e `rcls` nel PATH. Il checkout configurato da ciascuna CLI deve coincidere con quello passato a `satl register`. Puoi verificarlo con `fyls config view` o `rcls config view`. Kannon esegue lo script `./kls` del checkout e usa il suo kubeconfig in `.state`.

`stop` conserva i dati. `terminate --yes` invoca la pulizia del progetto, inclusi cluster e volumi. In RedCarbon questa operazione si chiama `delete`. FY e RedCarbon espongono uno stato aggregato con readiness delle risorse Tilt. Kannon restituisce pod e PVC dal proprio contesto Kubernetes. Per gli agenti il formato di `status --json` dipende perciò dal profilo.

Ogni CLI esistente registra già le proprie route portless. Per questo `routes` parte vuoto nei tre esempi. Aggiungi qui solo hostname nuovi. Ridurre gradualmente un profilo al runtime condiviso richiede trasferire insieme la gestione del cluster, delle route e dei dati al nuovo proprietario. Conserva nel Tiltfile build, seed, manifest e dipendenze del prodotto. I comandi specifici come `e2e` rimangono nel manifest come array di argomenti.
