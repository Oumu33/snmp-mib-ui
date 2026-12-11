[简体中文](README.md) | [English](README.en.md) | [繁體中文](README.zh-TW.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Español](README.es.md) | [Français](README.fr.md) | [Deutsch](README.de.md) | [Português](README.pt.md) | [Русский](README.ru.md) | [العربية](README.ar.md) | [हिन्दी](README.hi.md) | **Bahasa Indonesia** | [Tiếng Việt](README.vi.md) | [ไทย](README.th.md)

# mibui-fusion — Platform Pemantauan SNMP

**Platform pemantauan SNMP dengan MIB/OID sebagai warga kelas satu.**

Penerimaan perangkat dan pengumpulan data, deployment komponen pemantauan dan pengiriman konfigurasi melalui dua kanal (systemd / Docker), deployment kluster, grafik hubungan, dan sintesis kesehatan — mulai dari mengimpor MIB vendor hingga melihat grafik di Grafana, tanpa menulis satu baris pun konfigurasi pengumpulan secara manual. Seluruh 29 komponen terdaftar dapat di-deploy (Topology Exporter dan Redfish Exporter menggunakan kanal systemd dan terdaftar sebagai menunggu kalibrasi produksi); topology dan redfish-exporter berjalan melalui systemd (artefak resmi telah terdaftar dan terverifikasi melalui deployment nyata; tidak ada image Docker resmi, ditutup sesuai kebijakan).

[![GitHub stars](https://img.shields.io/github/stars/Oumu33/snmp-mib-ui?style=flat-square&logo=github)](https://github.com/Oumu33/snmp-mib-ui)
![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)
![Komponen](https://img.shields.io/badge/Komponen-29-7c3aed?style=flat-square)
![Mesin konfigurasi](https://img.shields.io/badge/Mesin%20konfigurasi-3-059669?style=flat-square)

![Grafik hubungan](docs/images/graph.png)

*Grafik hubungan (halaman inti): grafik komponen yang dihasilkan secara otomatis dari deployment, tautan, dan status pengumpulan yang sebenarnya. Siapa mengumpulkan data dari siapa, siapa menulis ke penyimpanan mana, dan tautan mana yang tidak diketahui — terlihat dalam sekejap. Status tidak diketahui tidak pernah dicat hijau.*

## Cara kerjanya

![Arsitektur](docs/images/architecture.svg)

1. **Terima dan pilih**: daftarkan perangkat dan kredensial, impor MIB vendor. Pemilihan OID secara bawaan langsung mengurai MIB; pemetaan semantik hanya memperkaya, tidak pernah menjadi gerbang.
2. **Ukur dulu, baru hasilkan**: wizard konfigurasi menguji setiap OID terhadap perangkat sebenarnya; hanya OID yang mengembalikan nilai yang dipilih. OID yang rusak secara eksplisit dipertahankan atau dibuang — jika gagal pengujian, tidak ada konfigurasi yang dihasilkan darinya.
3. **Hasilkan konfigurasi**: tiga mesin menghasilkan snmp.yml dan konfigurasi scrape vmagent sebagai pasangan, berdasarkan pilihan dan tautan. Tujuan penulisan ditulis ke dalam konfigurasi itu sendiri, tidak disembunyikan dalam flag deployment.
4. **Gabungkan, kirim, deploy**: konfigurasi digabungkan, tidak pernah ditimpa. Ke-29 komponen terdaftar di-deploy melalui systemd / Docker; Agent host hanya menulis berkas, memuat ulang, dan melaporkan per pesanan.
5. **Buat grafik dan sintesis**: pembuat panel secara otomatis mengonfigurasi grafik berdasarkan semantik dan mengirimkannya ke Grafana; platform terus-menerus memeriksa komponen dan sumber data serta mensintesis ringkasan dan grafik hubungan.

## Tangkapan layar

### Ringkasan platform

![Ringkasan platform](docs/images/overview.png)

*Penghitung global, panel kesehatan, dan deployment/anomali terbaru dalam satu layar, semuanya disintesis dari pemeriksaan langsung, dengan stempel waktu data di bagian atas.*

### Grafik hubungan

![Grafik hubungan](docs/images/graph.png)

*Lapisan komponen / lapisan topologi perangkat / lapisan overlay; setiap sisi sesuai dengan tautan atau hubungan pengumpulan yang sebenarnya.*

### Wizard deployment

![Wizard deployment](docs/images/deploy-wizard.png)

*Pilih komponen, versi, host, dan mode, lalu konfirmasikan berkas konfigurasi di editor yang dirender sebelum memesan.*

### Wizard pembuatan konfigurasi

![Wizard pembuatan konfigurasi](docs/images/config-gen.png)

*Delapan langkah menuju pembuatan: ringkasan, hasil validasi, dan pratinjau snmp.yml lengkap dalam satu layar; pengiriman dilakukan setelah versi disimpan.*

### Deployment kluster

![Deployment kluster](docs/images/cluster.png)

*Pilih host, tetapkan peran, dan pesan dalam satu layar; status grup hanya mengikuti verifikasi langsung, dan rollback hanya ditandai setelah pemeriksaan berhenti-dan-kosong yang sebenarnya.*

### Pembuat panel

![Pembuat panel](docs/images/panel-builder.png)

*Pilih sumber data dan perangkat, centang beberapa metrik, dan dapatkan grafik nyata (agregat / 10 teratas / daftar / dinding status) di tempat, lalu kirim ke Grafana.*

> Kebijakan perampingan UI: dokumentasi cara penggunaan ada di README ini; UI hanya menyimpan operasinya sendiri, tanpa dinding teks penjelasan — halaman hanya mempertahankan label bidang, judul langkah, dan tip ⓘ yang dibuka dengan klik.

## Deployment

### Opsi 1: Docker (direkomendasikan)

Satu kontainer melayani UI dan API pada port 3001; data berada di volume bernama `mibui-data`.

Image diterbitkan ke Alibaba Cloud Container Registry (ramah untuk penarikan dari Tiongkok). Pilih perintah untuk arsitektur mesin Anda dan jalankan langsung (tidak perlu mengkloning repo):

**x86_64 (amd64, PC / server umum):**

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped evans743/snmp-mib-ui:latest-amd64
```

**ARM64 (Raspberry Pi / server ARM / Apple Silicon):**

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped evans743/snmp-mib-ui:latest-arm64
```

Users in China can use the Alibaba Cloud mirror (`registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui`), x86_64 / ARM64:

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui:latest-amd64
```

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui:latest-arm64
```


Catatan: `latest` / `v3.0.0` adalah manifes multi-arsitektur; Docker juga akan menarik arsitektur yang tepat secara otomatis. Tag berversi per arsitektur bekerja dengan cara yang sama: `v3.0.0-amd64`, `v3.0.0-arm64`.

Atau gunakan compose (simpan berikut ini sebagai `docker-compose.yml`, lalu `docker compose up -d`):

```yaml
services:
  snmp-mib-ui:
    image: evans743/snmp-mib-ui:latest
    container_name: snmp-mib-ui
    restart: unless-stopped
    ports:
      - "3001:3001"
    volumes:
      - mibui-data:/app/data
    environment:
      TZ: Asia/Shanghai
volumes:
  mibui-data:
```

Untuk membangun secara lokal: kloning repo ini, komentari baris `image:` di `docker-compose.yml`, batalkan komentar `build: .`, lalu `docker compose up -d --build`.

Buka `http://<host>:3001`. Peluncuran pertama menjalankan wizard dua langkah: tetapkan kunci master → buat akun admin, lalu masuk. Data bertahan di volume `mibui-data` (`/app/data` di dalam kontainer, termasuk `platform.db`, kunci master `master.key`, cadangan, dan artefak deployment); memulai ulang/meningkatkan kontainer mempertahankan data. `docker compose down` mempertahankan volume; hanya `docker compose down -v` yang menghapusnya.

Variabel lingkungan opsional (di bagian `environment` pada `docker-compose.yml`):

- `MIBUI_VERIFY_VM_BASE_URL`: URL dasar VictoriaMetrics (sumber bukti untuk putusan deployment), bawaan `http://127.0.0.1:8428`; jika VM berjalan di host, gunakan `http://host.docker.internal:8428`.
- `TZ`: zona waktu; secara bawaan mengikuti pengaturan image, `Asia/Shanghai` dalam contoh compose.

Untuk mengubah port, edit sisi kiri `ports` di `docker-compose.yml` (mis. `"8080:3001"`).

### Opsi 2: Bangun dari sumber

Membutuhkan Go 1.26 dan Node 22.

```bash
cd frontend && npm ci && npm run build && cd ..
cd backend && go build -o server ./cmd/server && cd ..
mkdir -p run && cp backend/server run/ && cp -r backend/migrations backend/seed run/
mkdir -p run/configs && cp deploy/server.docker.yaml run/configs/server.yaml
cp -r frontend/dist run/web
cd run && MIBUI_WEB_ROOT=$PWD/web ./server
```

Buka `http://<host>:3001` dan selesaikan dua langkah peluncuran pertama yang sama. Data berada di `data/` di bawah direktori run (`platform.db`, kunci master, cadangan, artefak) — cadangkan seluruh direktori. Alamat dengar, jalur data, dll. diatur di `configs/server.yaml`.

## Dokumentasi fitur

<details>
<summary><b>Dokumentasi fitur (klik untuk memperluas semua bagian)</b></summary>

### Daftar isi

- [Grafik hubungan (/)](#sec-graph)
- [Wizard deployment (/deploy-wizard)](#sec-deploy-wizard)
- [Penautan komponen satu klik (langkah konfigurasi wizard deployment)](#sec-links)
- [Manajemen konfigurasi (/config-management)](#sec-config-management)
- [Wizard pembuatan konfigurasi (/config) — tiga mesin, delapan langkah](#sec-config-gen)
- [Ringkasan platform (/overview)](#sec-overview)
- [Pusat deployment (/deploy-center)](#sec-deploy-center)
- [Deployment kluster (/cluster-deploy)](#sec-cluster)
- [Deployment grup Nightingale (kunci komponen: nightingale)](#sec-nightingale)
- [Host dan detail host (/hosts)](#sec-hosts)
- [Perangkat (/devices)](#sec-devices)
- [Pendaftaran komponen dan versi (langkah 2 wizard deployment)](#sec-components)
- [Prometheus (kunci komponen: prometheus)](#sec-prometheus)
- [Categraf (kunci komponen: categraf)](#sec-categraf)
- [Paket panel komponen platform Grafana (dikirim otomatis bersama grafana)](#sec-grafana-pack)
- [Kredensial (/credentials)](#sec-credentials)
- [Perpustakaan MIB dan pohon OID (/mib-library, /mib-oid)](#sec-mib)
- [Aset templat (pensiun)](#sec-templates)
- [Kualitas pengumpulan (/quality)](#sec-quality)
- [Log (/logs)](#sec-logs)
- [Pusat peristiwa (/events)](#sec-events)
- [Audit (/audit)](#sec-audit)
- [Pusat tugas dan detail tugas (/tasks)](#sec-tasks)
- [Peluncuran pertama (/setup)](#sec-setup)
- [Pengaturan (/settings)](#sec-settings)
- [Cadangan dan pemulihan (halaman pengaturan)](#sec-backup)
- [Alat pengisian digest versi (perintah ops)](#sec-version-tool)
- [Sumber data (halaman "Sumber data" grup Ops)](#sec-datasources)
- [Pembuat panel (halaman "Pembuat panel" grup Ops)](#sec-panel-builder)
- [Empat warna status](#sec-states)

Setiap bagian dilipat secara bawaan; klik untuk membacanya secara lengkap.

<a id="sec-graph"></a>
<details>
<summary><b>Grafik hubungan (/)</b></summary>



- Klik simpul / sisi / grup host untuk detail; abu-abu = status tidak diketahui, dan status tidak diketahui tidak pernah dicat hijau.
- Sisi berasal dari pendaftaran nyata: hubungan deployment instans dan tautan yang disimpan oleh "penautan komponen satu klik" membentuk grafik secara otomatis. Ketika rekan dicopot pemasangannya atau alamatnya berubah, sisi dan tautan ditandai basi dengan alasannya, tidak pernah dipertahankan diam-diam.

</details>

<a id="sec-deploy-wizard"></a>
<details>
<summary><b>Wizard deployment (/deploy-wizard)</b></summary>



- Enam langkah: pilih komponen → pilih versi → pilih host → mode deployment → berkas konfigurasi → pratinjau dan pesan. Eksekusi deployment terbuka.
- Langkah versi menggunakan VersionPicker seluruh platform: pilih dari dropdown, tanpa nomor versi yang diketik manual. Opsinya adalah versi yang dikunci dengan bukti dalam registri versi (versi + sumber resmi + sha256, selaras dengan buku besar prep); himpunan kosong ditampilkan apa adanya.
- Langkah konfigurasi menampilkan keluaran configgen lengkap, dapat diedit melalui kanal draf platform dengan validasi; ini adalah baris config_versions yang sama yang disematkan oleh pesanan — frontend tidak pernah menyusun salinannya sendiri.
- Kunci idempotensi pesanan adalah hash rencana; dry_run adalah pra-pemeriksaan nyata, execute adalah eksekusi nyata.
- Mode templat (kotak centang pada langkah host): jangan pilih host dan hasilkan konfigurasi "versi templat, tidak terikat ke host mana pun" dari bawaan platform, untuk melihat pratinjau/mengedit templat terlebih dahulu. Versi templat tidak dapat dikirim langsung; mengaktifkannya menghapus centang host, dan mencentang host mana pun keluar dari mode templat.
- Pendaftaran artefak eksekusi: komponen systemd harus mendaftarkan artefak lokal satu per satu (jalur harus berada di dalam direktori artefak platform); untuk komponen mode docker, image adalah artefaknya (diverifikasi terhadap digest terkunci), tidak perlu pendaftaran.
- Pesanan dry_run tidak menulis apa pun ke disk (langkah konfigurasi menampilkan dilewati secara eksplisit); rekonsiliasi hash di disk muncul dalam tanda terima pesanan execute.
- Langkah komponen: mencentang komponen secara otomatis menyertakan semua dependensi; menolak dependensi sementara kekurangannya diblokir oleh API pratinjau.
- Langkah host: hanya host yang telah diterima yang dapat dipilih; host yang belum diterima/pensiun diblokir.
- Langkah mode: per komponen, pilih systemd atau docker; mode yang berbeda berarti rencana yang berbeda. Image Docker di-deploy melalui compose terhadap digest terkunci. "Deteksi Docker" memeriksa secara langsung dan menulis kembali ke catatan host, dan pra-pemeriksaan deployment memeriksa ulang.
- Langkah pratinjau/pesanan: pesanan pemasangan membawa versi yang ditetapkan pada langkah konfigurasi — komponen yang tidak diubah menggunakan aslinya yang dihasilkan, yang diubah menggunakan draf yang divalidasi.
- Langkah komponen adalah kisi ubin: semua komponen dalam satu layar (hanya nama), klik ubin untuk mengalihkan; komponen yang tidak terdaftar tampil sebagai ubin nonaktif.
- Percepatan penarikan image (dua lapisan): ① awalan image (Pengaturan "Percepatan penarikan image", hanya admin): registri resmi selalu menjadi bawaan dan sumber kebenaran; Anda dapat menetapkan satu awalan registri cermin, atau membiarkannya kosong untuk penarikan resmi langsung. Dengan awalan, penarikan mencoba awalan terlebih dahulu dan tetap memverifikasi terhadap digest terkunci (ketidakcocokan = tolak); jika awalan gagal atau digest tidak cocok, secara otomatis kembali ke sumber resmi. Platform tidak mengirimkan alamat cermin publik bawaan. ② pemanasan awal pesanan: setelah pesanan deployment execute dibuat, platform menarik terlebih dahulu image yang dibutuhkannya, berdasarkan digest terkunci, ke setiap host target, sehingga langkah deployment formal mengenai yang lokal. Hasil pemanasan awal dicatat dalam peristiwa tugas pesanan; kegagalan pemanasan awal tidak memblokir pesanan (langkah formal menarik lagi sendiri); pesanan pra-pemeriksaan dry_run tidak melakukan pemanasan awal.

</details>

<a id="sec-links"></a>
<details>
<summary><b>Penautan komponen satu klik (langkah konfigurasi wizard deployment)</b></summary>


- Bidang yang membutuhkan alamat rekan dalam konfigurasi (jenis "hop berikutnya" di panel kanan wizard) tidak lagi perlu diisi manual: di bawah bidang, "Tautkan komponen yang telah di-deploy" mencantumkan rekan yang sudah di-deploy di platform (komponen @ host + alamat lengkap yang akan ditulis). Centang satu dan klik "Simpan tautan dan tulis ulang konfigurasi"; platform menyusun alamat dari host rekan dan port terdaftar serta menulis ulang konfigurasi secara lengkap. Kemudian simpan draf, validasi, dan pesan seperti biasa — tanpa menyentuh berkas konfigurasi.
- Hanya rekan dalam status berjalan yang dapat dipilih; rekan dengan status abnormal atau titik akhir yang hilang (host tanpa IP manajemen, komponen tanpa port terdaftar) diabu-abukan dengan alasannya. Bidang pilihan ganda: penulisan jarak jauh vmagent (beberapa rekan, beberapa flag), storageNode vminsert/vmselect (digabung koma); sisanya pilihan tunggal.
- Rekan tertaut dicantumkan di bawah bidang dan dapat dilepas tautannya satu per satu: setelah melepas tautan, konfigurasi ditulis ulang dari rekan yang tersisa; melepas semua tautan memulihkan nilai sebelum penautan.
- Tautan disimpan dan secara otomatis masuk ke grafik hubungan (sisi tautan). Ketika rekan berganti host/port atau dicopot pemasangannya, tautan lama ditandai "alamat berubah / rekan hilang" alih-alih diam-diam menunjuk ke alamat lama — centang ulang dan simpan untuk memperbarui konfigurasi ke alamat saat ini.
- Penautan adalah per host tunggal: dengan beberapa host dipilih di wizard, deploy per host terlebih dahulu, lalu tautkan dalam wizard host tunggal.
- Bidang yang saat ini dapat ditautkan: remote_write vmagent/alloy (rekan vmauth, victoria-metrics, vminsert), keluaran telegraf (victoria-metrics, vmauth), push promtail (loki, victoria-logs), storageNode vminsert/vmselect (vmstorage).
- Penulisan jarak jauh vmagent adalah pengecualian (tautan jenis flag): vmagent hanya menghormati flag awal dan pengurai konfigurasi scrape-nya secara eksplisit menolak bagian remote_write — tautan hanya disimpan, berkas konfigurasi tidak disentuh, dan pada saat deployment docker platform menghasilkan flag -remoteWrite.url dari tautan ke argumen kontainer; setelah mengubah tautan, deploy ulang vmagent untuk menerapkannya. Status tautan masuk ke hash rencana, sehingga memesan ulang setelah perubahan tautan tidak ditelan oleh pemutaran ulang idempoten. Di bawah kanal systemd, flag vmagent berada di berkas unit; ini mengikuti setelah pembuatan unit menyusul.
- Di bawah kanal docker, -storageNode vminsert/vmselect juga dirender oleh platform pada saat deployment: nilai tertaut jika tautan storageNode ada, jika tidak alamat host rekan yang dapat dijangkau (<IP manajemen host>:8400/8401) — tidak lagi 127.0.0.1 di dalam kontainer yang tidak dapat dijangkau.

</details>

<a id="sec-config-management"></a>
<details>
<summary><b>Manajemen konfigurasi (/config-management)</b></summary>


- Entri mandiri (grup Ops): konfigurasi semua komponen yang telah di-deploy diterima secara otomatis, dengan inventaris layar pertama yang lengkap (host/komponen/versi saat ini/status penyimpangan/kesehatan); instans yang ada dapat diterima dengan satu klik. Penyimpangan "tidak diketahui" berarti belum pernah dikirim atau belum diterima (tidak ada versi aktif untuk dibandingkan). "Target tautan" dalam baris adalah berkas pembawa tempat versi nyata dipasang (klik untuk mengelola; satu pembawa dapat menampung beberapa versi).
- Tindakan dalam baris: lihat riwayat versi, kirim versi yang dipilih, picu rekonsiliasi penyimpangan, adopsi-dan-konfirmasi (ketika status host berbeda dari platform, lihat diff terlebih dahulu, lalu putuskan untuk mengadopsinya sebagai versi platform atau menimpanya dengan pengiriman). Rekonsiliasi penyimpangan hanya membandingkan hash berkas host terhadap versi aktif dan menandai — tidak pernah menimpa. Adopsi menarik berkas host saat ini kembali sebagai draf platform yang menjadi versi aktif saat dikonfirmasi (baik untuk penyelarasan pertama setelah penerimaan).
- Lima pemeriksaan berjalan otomatis sebelum pengiriman: hash konten cocok dengan objek yang divalidasi, versi aktif tidak diubah orang lain, konfirmasi perbedaan ketika garis dasar bukan versi aktif saat ini, konfirmasi ganda perubahan penghapusan modul/kelas autentikasi, dan metode penerapan komponen terverifikasi. Kegagalan apa pun memblokir dengan alasan yang dicantumkan.
- Setelah kanal deployment selesai, status penerimaan ditulis kembali secara otomatis — tanpa pendaftaran manual.

</details>

<a id="sec-config-gen"></a>
<details>
<summary><b>Wizard pembuatan konfigurasi (/config) — tiga mesin, delapan langkah</b></summary>



Ketiga mesin pengumpulan (SNMP, Telegraf, Categraf) berbagi satu wizard delapan langkah dengan langkah dan aturan yang identik; hanya bentuk bagian penulisan pada langkah 6 yang berbeda:

1. **Pilih mesin dan versi komponen**: pilih mesin (snmp / telegraf / categraf), lalu komponen pengumpul dan versinya (dropdown versi = versi terkunci dalam registri). Dengan mesin snmp, vmagent dicentang otomatis dan dikunci sebagai pendamping wajib (snmp_exporter hanya menerjemahkan, vmagent yang melakukan scraping) dan tidak dapat dihapus centangnya.
2. **Pilih perangkat target**: pilih ganda perangkat yang telah diterima; perangkat yang kekurangan prasyarat pembuatan diabu-abukan dengan alasannya (tanpa kredensial, tanpa instans pengumpul pemilik, dll.) sehingga perangkat rusak tidak pernah menyelinap ke pembuatan.
3. **Pilih modul MIB**: modul yang berlaku dicantumkan dari gabungan kategori perangkat terpilih (keberlakuan = registri semantik × himpunan bawaan jenis perangkat; lldp_neighbor adalah khusus topologi, opt-in; modul ups hanya berlaku untuk device_type=ups; modul tingkat aset tetap di luar himpunan polling, tetapi snmp.yml tetap memuatnya secara lengkap).
4. **Pilih OID / kolom tabel**: katalog MIB adalah proyeksi registri semantik; modul di luar tabel gagal tertutup. Tabel dipilih per kolom, dan ifName selalu disertakan. Pilihan cepat kategori OID berada di atas (lalu lintas antarmuka / kesalahan & drop / status antarmuka / CPU / sensor kesehatan / sistem / aset / LLDP / UPS, selaras dengan keluarga semantik); mengklik kategori memilih/membatalkan pilihan seluruh keluarga, tersinkron dua arah dengan pilihan per item.
5. **Verifikasi langsung per item**: setiap item terpilih benar-benar dikumpulkan (GET skalar, walk kolom tabel dibatasi 20 baris); hanya item bernilai yang lulus, item rusak dibuang secara bawaan (atau dipertahankan secara eksplisit, ditandai user_kept_after_failed_test); seluruh pengujian dicatat audit. Syarat pembuatan: setiap perangkat×modul memiliki setidaknya 1 OID yang lulus-atau-dipertahankan dan himpunan pilihan tersimpan; pilihan tertunda di modul lain untuk perangkat terpilih memblokir seluruh perangkat itu; ketika instans pengumpul pemilik berbeda antarperangkat, perangkat pertama yang menang.
6. **Tujuan penulisan dan penautan**: "backend pemantauan mana yang ditulis" diputuskan di sini, bukan oleh flag deployment: pilih target penulisan dari daftar sumber data (atau rekan yang telah di-deploy melalui penautan satu klik), dan platform merender bagian penulisan ke keluaran — mesin snmp merender remoteWrite dan target scrape vmagent, telegraf merender [[outputs.*]], categraf merender [[writers]]; tanpa pilihan menggunakan bawaan templat (loopback host tunggal). Baik tujuan scrape maupun penulisan terlihat dan dapat diedit dalam keluaran.
7. **Hasilkan konfigurasi**: per mesin, draf config_versions dibuat (status=generated, tidak pernah langsung ke aktif): mesin snmp menghasilkan snmp.yml + konfigurasi scrape vmagent sebagai pasangan (validasi penutupan referensi mensyaratkan instans exporter target sudah memiliki snmp.yml modul itu, jadi snmp.yml dulu); telegraf menghasilkan konfigurasi pengumpulan dengan inputs.snmp; categraf menghasilkan bagian writers konfigurasi utama plus konfigurasi plugin pembawa eksternal (conf/input.snmp/snmp.toml). Draf dapat diedit dan divalidasi lebih lanjut di wizard deployment.
8. **Kirim**: lima pemeriksaan pra-pengiriman (hash konten, versi aktif tidak diubah orang lain, konfirmasi perbedaan non-garis-dasar, konfirmasi ganda perubahan penghapusan/kelas autentikasi, verifikasi metode penerapan), lalu gerbang kunci matriks penerapan. Konfigurasi scrape vmagent tidak ditimpa secara keseluruhan — hanya bagian job yang dikelola platform yang ditambah/diperbarui (diidentifikasi oleh job_name); semua job lain yang ada di target (termasuk yang ditulis tangan) dipertahankan, berkas di lokasi dicadangkan sebelum pengiriman (5 terakhir, bergulir), dan pengiriman dihitung diterapkan hanya setelah validitas YAML + pemuatan ulang berhasil. Setelah diterapkan, putusan bidang data yang memutuskan (setiap instans target up + sampel bisnis tiba). Urutan pengiriman (mesin snmp): konfigurasi scrape vmagent dulu, tunggu diterapkan, lalu snmp.yml; pengiriman terbalik atau bersamaan diblokir. Modul siklus lambat (pengambilan sampel ≥300 detik) mendapat jendela putusan berdasarkan siklusnya sendiri, dan catatan putusan mengatakan "siklus lambat sedang berjalan" — itu aturan menunggu, bukan kegagalan.

</details>

<a id="sec-overview"></a>
<details>
<summary><b>Ringkasan platform (/overview)</b></summary>



- Satu layar: penghitung langsung dan daftar anomali untuk host/instans/pesanan/penyimpangan konfigurasi/cadangan, dari GET /api/overview (agregasi nyata; kosong ketika tidak ada data, tidak pernah dibuat-buat).
- Kartu "penyimpangan konfigurasi" melompat ke halaman manajemen konfigurasi untuk detail.

</details>

<a id="sec-deploy-center"></a>
<details>
<summary><b>Pusat deployment (/deploy-center)</b></summary>


- Pusat deployment hanya melakukan "kemajuan + catatan": daftar pesanan menampilkan nomor pesanan, jenis, target (host · komponen), bilah kemajuan langsung (langkah x/y, menyegarkan otomatis saat berjalan, komponen yang sama dengan halaman kluster), status, dan waktu mulai/selesai; tindakan baris hanya detail langkah, coba lagi langkah gagal, dan rollback seluruh pesanan. Pesanan tidak dibuat di sini: peningkatan/pembaruan konfigurasi/offline melalui tindakan tingkat instans di pendaftaran host, pemasangan melalui wizard deployment, dan keluaran konfigurasi plus rekonsiliasi penyimpangan dilihat/dimulai per host di halaman detail host.
- Mengirim versi yang matriks penerapannya belum terverifikasi (pending_verify) mengembalikan 422.
- Rollback seluruh pesanan ("Rollback seluruh pesanan" pada baris pesanan): pratinjau dulu — per host dan komponen, versi/konfigurasi yang akan dikembalikan dan alasan tidak rollback (tidak ada versi sebelumnya, perubahan kemudian, dll.); saat dikonfirmasi pesanan rollback dibuat dan dieksekusi (POST /api/deploy-orders/:id/rollback). Pesanan rollback itu sendiri tidak rollback otomatis.
- Peningkatan dengan konfigurasi: saat membuat pesanan "peningkatan" instans di pendaftaran host Anda dapat membawa pilihan konfigurasi — pratinjau peningkatan mencantumkan perbedaan templat baru-vs-lama item per item; centang perbedaan mana yang dibawa, yang tidak dicentang mempertahankan nilai lama. Dua mode perbandingan: tiga arah ketika render templat asli konfigurasi saat ini dapat dilacak (memisahkan edit manual dari perubahan templat); dua arah jika tidak (mencantumkan setiap perbedaan antara konfigurasi saat ini dan templat baru, secara bawaan mempertahankan konten saat ini). Saat dikonfirmasi pesanan peningkatan dibuat: konfigurasi baru ditulis setelah pertukaran biner dan sebelum memulai versi baru, dan menjadi aktif hanya setelah ketiga langkah putusan lulus; kegagalan langkah apa pun pertama-tama menulis kembali konfigurasi lama, lalu memulihkan biner lama; jika pemulihan gagal, pesanan rollback seluruh pesanan dibuat otomatis.
- Gerbang cadangan pra-tindakan: pesanan pemasangan, rollback seluruh pesanan, siklus hidup, dan pembaruan konfigurasi mengambil cadangan platform (jenis "pre-action") sebelum pembuatan pesanan execute; kegagalan cadangan menolak pesanan langsung (503 pre_action_backup_failed) — tidak pernah mengeksekusi dalam status rusak. dry_run tidak memicunya.
- Mutex berjalan instans yang sama: jika komponen yang sama di host yang sama sudah memiliki pesanan pemasangan/peningkatan/pencopotan yang berjalan (belum terminal), membuat pesanan baru untuk slot yang sama ditolak (409 order_inflight_conflict, menyebut pesanan yang berjalan) — komponen dependensi juga berada di dalam permukaan mutex (mis. sementara pesanan promtail berjalan, dependensinya loki tidak dapat dipensiunkan terlebih dahulu). Buat pesanan setelah yang berjalan selesai; mengirim ulang rencana yang sama tetap melalui pemutaran ulang idempoten dan bukan konflik; pesanan dry_run tidak berpartisipasi.
- Cadangan templat untuk pemasangan pertama tanpa konfigurasi: ketika pesanan pemasangan tidak membawa versi konfigurasi, komponen dengan templat wizard mendapatkan konfigurasi bawaan yang dirender platform yang ditulis dan dikirim (agar kontainer tidak crash-loop karena berkas konfigurasi hilang). Jika berkas sudah ada di host: identik byte dengan templat saat ini → diterima sebagai ada; render templat platform lama yang tidak diaktifkan di bawah manajemen versi konfigurasi → disegarkan otomatis ke templat saat ini (tanda terima langkah ditandai template_refreshed); konfigurasi yang disediakan operator dan berkas di bawah versi aktif tidak pernah ditimpa.
- Pencopotan/offline (pensiun): pemensiunan instans melalui pesanan siklus hidup; setelah pensiun, penerimaan konfigurasi keluar secara sinkron (ditandai pensiun dalam daftar manajemen konfigurasi, tidak lagi dalam rekonsiliasi penyimpangan).
- Laporan deployment: setelah setiap pesanan selesai, laporan deployment-nya (ringkasan komponen/host/versi/hasil) dapat diekspor dari pusat deployment.
- Jalur artefak untuk pesanan siklus hidup wajib pada saat execute; sha256 dihitung pada pembuatan pesanan dan direkonsiliasi terhadap digest terkunci dalam registri versi.
- Area daur ulang (tujuan rollback): rollback seluruh grup berjalan per grup di halaman deployment kluster (dengan konteks putusan seluruh grup); pencopotan/pensiun melalui "Offline" pada baris instans di pendaftaran host (opsional menghapus data juga); rollback versi konfigurasi berjalan per versi di halaman manajemen konfigurasi.
- Pratinjau rencana dan pemesanan pemasangan terjadi di wizard deployment; pratinjau rencana tidak disimpan, dan halaman ini tidak memiliki daftar rencana historis.
- Tindakan tingkat instans (baris yang diperluas di pendaftaran host dan tabel instans detail host): setiap baris memiliki "Peningkatan", "Pembaruan konfigurasi", dan "Offline" — peningkatan memilih versi target dari registri (dinonaktifkan dengan catatan "sudah terbaru" ketika tidak ada versi lebih tinggi); pembaruan konfigurasi memilih target konfigurasi dan versi instans itu untuk dikirim; offline adalah pesanan pencopotan (opsional menghapus data). Ketiganya membuat pesanan melalui mesin pesanan, lalu melompat ke pusat deployment untuk kemajuan.

</details>

<a id="sec-cluster"></a>
<details>
<summary><b>Deployment kluster (/cluster-deploy)</b></summary>



- Wizard langkah untuk membangun kluster (tiga langkah, masing-masing dapat dikunjungi ulang, status dipertahankan): langkah 1 pilih host (tidak ada host dicentang = tidak dapat lanjut); langkah 2 tetapkan peran (komposisi per baris peran: vmstorage/vminsert/vmselect/vmauth, centang peran per host; vmauth wajib dan dicentang secara bawaan di host pertama; konflik port ditandai di tempat); langkah 3 atur parameter dan konfirmasi pesanan (nama grup, satu versi terkunci untuk seluruh kluster, mode deployment/eksekusi, akun/sandi vmauth, konfirmasi skala; jumlah shard = jumlah host penyimpanan, faktor replikasi diturunkan otomatis — 2 ketika host penyimpanan ≥2, 1 untuk host tunggal). Tidak ada langkah templat/profil: apa yang Anda lihat adalah yang dipesan; setelah pemesanan, pesanan per simpul dieksekusi sebagai satu batch.
- vmauth wajib: ia mendarat bersama kluster dalam deployment seluruh kluster; ia juga dapat di-deploy mandiri sebagai instans normal agar vmagent/vmalert memilihnya sebagai entri remoteWrite. Setelah deployment seluruh kluster, vmauth mendaftar otomatis sebagai sumber data, dan putusan kluster menjadi hijau hanya setelah penulisan nyata dan kueri nyata melaluinya lulus.
- Seluruh kluster, satu pesanan: pengiriman grup = sub-pesanan per simpul dieksekusi sebagai satu batch; jika simpul mana pun dalam grup gagal, seluruh grup tidak dikirim. Rollback adalah satu tindakan "Rollback seluruh grup" dalam daftar grup (anggota dipensiunkan satu per satu, data dipertahankan). Setelah deployment platform menjalankan otomatis satu putusan seluruh kluster (baris grup ditandai "auto"); juga dapat dijalankan ulang manual.
- Putusan kluster = kuorum online + cakupan shard penuh + faktor replikasi terpenuhi; jika status simpul mana pun tidak diketahui, seluruh grup tidak dinilai sehat (tidak diketahui tidak pernah hijau). Menghentikan satu simpul penyimpanan membuat putusan tidak hijau dan menyebut shard yang tidak tercakup; kembali hijau setelah pemulihan.
- Penambahan skala: data lama tidak menyeimbangkan ulang otomatis setelah menambah simpul penyimpanan; penambahan skala membutuhkan jendela manual. Sebelum pengiriman ada langkah "konfirmasi anotasi penambahan skala"; tanpa konfirmasi API memblokir dengan 422.
- Isolasi per grup: setiap grup memiliki basis isolasi (grup pertama 0, lalu bertambah); port bergeser berdasarkan basis (+100/grup), nama kontainer/direktori/unit membawa akhiran grup, sehingga beberapa kluster dapat hidup berdampingan di satu host; grup yang ada mempertahankan basis 0, tidak berubah.
- Prasyarat: komponen kluster dalam registri (vmstorage/vminsert/vmselect/vmauth) harus terdaftar penuh dalam registri komponen (seed) terlebih dahulu; halaman memblokir dengan perintah jika ada yang hilang.
- Aturan parameter: faktor replikasi (-replicationFactor) diatur di sisi vminsert, ≤ jumlah shard; jumlah shard = jumlah simpul peran penyimpanan, dihitung otomatis; ko-lokasi = beberapa peran di satu host.
- Aturan bidang formulir: versi kluster = keempat komponen terkunci ke satu versi, dipilih sekali; kanal deployment = satu kanal untuk seluruh grup (docker atau systemd); mode eksekusi execute = pengiriman nyata, dry_run = pra-pemeriksaan nyata + hanya-baca (tidak ada yang mendarat di host).
- Peningkatan bergulir seluruh kluster: "Tingkatkan seluruh grup…" pada baris grup, pilih versi target, dan seluruh kluster bergulir simpul demi simpul terkunci ke satu versi (simpul yang memuat entri vmauth bergulir terakhir; di dalam simpul storage→insert→select→auth). Setiap simpul harus lulus pemeriksaan sebelum lanjut; kegagalan simpul mana pun menghentikan guliran dan menampilkan status versi campuran apa adanya. Setelah guliran berhenti atau selesai, "Turunkan ke versi pra-peningkatan" menggulir seluruh kluster kembali secara terbalik dari snapshot pra-guliran. Satu putaran putusan berjalan otomatis setelah peningkatan selesai.

</details>

<a id="sec-nightingale"></a>
<details>
<summary><b>Deployment grup Nightingale (kunci komponen: nightingale)</b></summary>


- Nightingale tidak menggunakan pemasangan biasa: grup harus dibuat melalui titik akhir grup (pesanan pemasangan polos diblokir dengan perintah untuk menggunakan pembuatan grup) — MySQL + Redis + Nightingale itu sendiri, tiga layanan dalam satu pesanan, hidup dan mati bersama, rollback seluruh grup.
- Parameter grup: host target, versi, mode eksekusi (dry_run/execute), sandi admin (wajib, ≥8 karakter, sandi bawaan resmi dilarang — admin dibuat dengan sandi ini pada peluncuran pertama dengan semantik ganti paksa), sandi MySQL (opsional; dihasilkan platform dan disimpan sebagai profil kredensial), sumber data VM (dipilih secara eksplisit dari daftar sumber data, digunakan untuk mendaftarkan sumber data metrik Nightingale di dalam grup).
- Tabel dibuat otomatis pada peluncuran pertama; setelah deployment sumber data VM mendaftar otomatis ke Nightingale (dapat dipilih langsung di sana untuk grafik dan peringatan). Nama grup bawaan adalah host-<nomor host>; membuat grup lain di host yang sama bertabrakan pada nama — ubah nama grup dan coba lagi.
- Pemensiunan melalui rollback seluruh grup: ketiga layanan dipensiunkan satu per satu dan diverifikasi berhenti dan kosong sebelum tanda "telah di-rollback" mendarat.

</details>

<a id="sec-hosts"></a>
<details>
<summary><b>Host dan detail host (/hosts)</b></summary>


- Penerimaan host, pemasangan Docker, dan status berada di sini; daftar perintah pemasangan Docker masuk ke log tugas dan audit.
- Status instans dirender sebagaimana disintesis dari empat sumber, apa adanya; audit dapat difilter berdasarkan jenis objek host.
- Halaman host hanya menyimpan referensi kredensial; profil kredensial dikelola di halaman "Kredensial".
- Pemasangan Docker adalah tugas berdurasi menit: setelah nomor tugas kembali, pantau kemajuan dan ekor log di pusat tugas; telusuri langkah dan tanda terima melalui pusat tugas berdasarkan nomor pesanan deployment.

</details>

<a id="sec-devices"></a>
<details>
<summary><b>Perangkat (/devices)</b></summary>


- Impor CSV: baris kesalahan ditampilkan satu per satu, tidak pernah kegagalan seluruh batch yang diam.
- Interval pengumpulan tingkat perangkat adalah bawaan; interval sebenarnya masuk ke tingkat lalu lintas/status/kesehatan/tetangga pada lapisan himpunan pilihan dan modul.
- Batas: tindakan perangkat batch POST /api/devices/batch tidak memiliki panel di halaman ini.
- Presentasi saat ini adalah daftar perangkat minimal; paginasi/pemfilteran/ekspor CSV tidak ada di halaman ini.
- Pengaktifan SNMP satu klik melalui SSH (tindakan baris "Aktifkan melalui SSH"): pertama buat kredensial SSH di halaman kredensial (kunci privat device_config_ssh / ssh_password), pilih kredensial di laci dan ikat perangkat → "Deteksi merek dan status SNMP" (pemeriksaan hanya-baca mengidentifikasi merek secara otomatis; sidik jari host didaftarkan pada pandangan pertama, dibandingkan secara ketat sesudahnya) → isi komunitas v2c atau pengguna/autentikasi/enkripsi v3 plus nama/lokasi/kontak sistem → "Pratinjau perintah lengkap" dan periksa satu per satu (mengubah parameter memerlukan pratinjau ulang) → "Aktifkan dalam satu klik" (kode konfirmasi risiko tinggi) → gema per perintah, berhenti pada kesalahan tanpa coba lagi, akhirnya GET sysDescr SNMP nyata dengan parameter baru — hanya lulus yang dihitung aktif. Sepuluh merek: Linux generik (net-snmp, memasang paket otomatis jika hilang, terverifikasi pada perangkat keras nyata), Huawei/Cisco/H3C/Juniper/Arista/Fortinet/MikroTik/Dell/HPE (perintah diverifikasi baris demi baris terhadap referensi perintah resmi vendor; merek tanpa verifikasi perangkat keras nyata ditandai "menunggu kalibrasi produksi" di UI — periksa perintah lengkap pada perangkat uji sebelum penggunaan produksi). Audit hanya mencatat ID kredensial dan hash perintah, tidak pernah sandi.

</details>

<a id="sec-components"></a>
<details>
<summary><b>Pendaftaran komponen dan versi (langkah 2 wizard deployment "Pendaftaran versi")</b></summary>


- Perpustakaan komponen telah meninggalkan navigasi tingkat atas: pendaftaran komponen/versi/artefak dan manajemen versi berada di laci "Pendaftaran versi" di samping langkah 2 "Pilih versi" dalam wizard deployment; alamat /components lama mengalihkan ke wizard dan membuka laci itu. Tampilan pendaftaran hanya menyajikan pendaftaran dan versi; ia tidak men-deploy langsung.
- Kebijakan kanal Alertmanager: saat ini hanya email / Webhook (batas fase-1, kanal lain belum terintegrasi); judul laci komponen hanya menyatakan tujuannya, kebijakan perencanaan dicatat di sini saja.
- Manajemen versi mengikuti VS-1: mengubah versi bawaan = tepat satu pembalikan + audit. Cakupan kanal Docker dan digest image resmi ada dalam buku besar internal.

</details>

<a id="sec-prometheus"></a>
<details>
<summary><b>Prometheus (kunci komponen: prometheus)</b></summary>


- Komponen ekstensi platform, berbeda dari konfigurasi scrape vmagent: berkas konfigurasinya sendiri adalah prometheus-server.yml (konfigurasi scrape vmagent adalah prometheus.yml — tidak ada tabrakan nama); versi bawaan v3.16.0, dapat di-deploy melalui docker dan systemd.
- Penggunaan: dalam wizard deployment, centang prometheus seperti komponen apa pun → pilih versi → pilih host → pilih kanal → edit konfigurasinya pada langkah 5 (global/scrape_configs/remote_write/rule_files dan bagian tingkat atas lainnya) → simpan draf dan validasi (ia memiliki validasi konfigurasi khusus: bidang tingkat atas atau bentuk bagian yang salah disebut dengan nomor baris) → buat pesanan dan kirim.
- Titik akhir kesehatan /-/healthy (9090); setelah deployment ia mendaftar otomatis sebagai sumber data (jenis Prometheus) dan dapat dipilih oleh penautan grafana sebagai sumber data metrik; vmagent dapat menulis jarak jauh ke dalamnya, setelah itu pemeriksaan pada halaman sumber data harus menunjukkan up.
- Catatan: perubahan konfigurasi melalui pesanan pembaruan konfigurasi (cadangan otomatis sebelum pemesanan; kegagalan cadangan menolak pesanan); berkas aturan yang dirujuk oleh rule_files harus ada di jalur pendaratan pada host target — itu tanggung jawab Anda.

</details>

<a id="sec-categraf"></a>
<details>
<summary><b>Categraf (kunci komponen: categraf)</b></summary>


- Komponen formal: dapat dipilih dalam wizard deployment, kanal docker / systemd pada rantai yang sama dengan komponen lain; interval pengumpulan bawaan 60 detik.
- Langkah konfigurasi wizard menulis konfigurasi utama config.toml (templat platform): [global] mengambil nama host terpilih, providers=["local"]; [[writers]] secara bawaan ke host pertama :8428 — ubah ke target penulisan nyata; bagian [http] mengaktifkan pendengaran pada :20090, titik akhir kesehatan /metrics (aturan kesehatan dicatat sebagai akan-diverifikasi hingga pemeriksaan langsung mengisinya; platform tidak berpura-pura terverifikasi).
- Bagian ibex dan heartbeat Nightingale membutuhkan alamat server n9e, yang tidak di-hardcode platform: kedua bagian mati dan alamat kosong dalam templat; isi saat dibutuhkan.
- Konfigurasi plugin SNMP masih dihasilkan per perangkat pada halaman "Pembuatan konfigurasi" (conf/input.snmp/snmp.toml), jalur terpisah dari men-deploy komponen itu sendiri: di bawah systemd konfigurasi plugin mendarat di direktori yang sama dengan konfigurasi utama dan dimuat melalui penyedia lokal; di bawah docker hanya berkas konfigurasi utama yang dipasang hari ini, dan konfigurasi plugin harus ditempatkan ke /etc/categraf/input.snmp/ kontainer secara terpisah (celah yang diketahui).
- Baris versi (v0.5.24/v0.5.23/v0.5.22/v0.5.19) semuanya menunggu verifikasi saat pendaftaran; pesanan terbuka hanya setelah digestfill mengisi digest image/aset.

</details>

<a id="sec-grafana-pack"></a>
<details>
<summary><b>Paket panel komponen platform Grafana (dikirim otomatis saat men-deploy grafana)</b></summary>


- Ketika grafana di-deploy dengan sumber data metrik tertaut, platform menghasilkan paket panel "Komponen platform" di samping penyediaan sumber data, mendarat di folder Grafana "Komponen platform" (pengiriman penyedia berkas). Panel perangkat menggunakan kanal panel perangkat halaman MIB; keduanya tidak pernah bercampur.
- Panel mana yang disertakan bergantung pada dua hal: bentuk backend di balik sumber data metrik (VictoriaMetrics simpul tunggal / kluster VM / Prometheus) plus komponen yang berjalan di host yang sama atau dalam pesanan yang sama dengan grafana (vmagent/vmalert/prometheus) — komponen yang hilang berarti panel yang hilang.
- Panel merujuk sumber data melalui variabel dashboard DS_METRICS, tidak pernah uid atau alamat yang di-hardcode; uid membawa awalan tetap mibui-plat-, dan deployment ulang menimpa uid yang sama. Berkas lama dalam direktori panel dibersihkan sebelum pengiriman, sehingga perubahan komposisi (komponen offline, perubahan bentuk backend) tidak meninggalkan panel basi.
- Grafana tanpa sumber data metrik tertaut: seluruh paket dilewati, alasan ditulis dalam detail pesanan deployment, dan pesanan tidak diblokir. Agar panel menggambar kurva, /metrics komponen ini sendiri harus sudah di-scrape ke sumber data terpilih.

</details>

<a id="sec-credentials"></a>
<details>
<summary><b>Kredensial (/credentials)</b></summary>


- Profil bernama; teks biasa masuk, terenkripsi saat istirahat, tertutup saat keluar; ubah profil sekali dan setiap referensi mengikuti.
- Rotasi ("Rotasi" baris profil): rotasi tiga langkah berstatus — pertama uji konektivitas dengan sandi baru terhadap perangkat/instans yang merujuk profil; hanya alihkan referensi setelah pengujian lulus, mempertahankan sandi lama selama 24 jam untuk rollback satu klik; jika pengujian gagal, tidak ada yang beralih dan objek yang gagal disebut. Seluruh rotasi diaudit. Edit polos (non-rotasi) berlaku segera tanpa pengujian — gunakan rotasi untuk kredensial penting.
- Kredensial SNMP hanya-baca di seluruh platform; sandi v3 adalah muatan slot rahasia (#auth/#priv hanya mencatat slot kunci).
- Komunitas tulis / izin tulis tidak dapat diprofilkan; string komunitas adalah bahan hanya-baca dan tidak pernah digemakan setelah pemrofilan.
- Saat mengedit profil, membiarkan rahasia/sandi kosong mempertahankan nilai saat ini; kunci privat SSH mengambil teks PEM OpenSSH lengkap; sandi SSH adalah solusi sementara — utamakan kunci privat; kredensial api_token tidak mendukung rotasi berstatus, edit profil langsung.
- Inspeksi kredensial = satu GET sysUpTime.0 tunggal ke setiap perangkat yang merujuk profil; perubahan klasifikasi diaudit.

</details>

<a id="sec-mib"></a>
<details>
<summary><b>Perpustakaan MIB dan pohon OID (/mib-library, /mib-oid)</b></summary>


- Paket MIB harus lulus tiga validasi — sintaks, kelengkapan IMPORTS, definisi objek; paket gagal tidak pernah masuk pohon OID. Pohon OID hanya memproyeksikan paket terverifikasi dan seed preset; asal pilihan adalah vendor_mib | rfc | measured.
- Impor perpustakaan MIB: berkas lepas melalui POST /api/mib-packages, paket zip melalui POST /api/mib-packages/import; merek diverifikasi berdasarkan rentang nomor perusahaan (Huawei 2011 / H3C 25506 / Cisco 9).
- Daftar hitam menjaga terhadap tabel sangat besar / walk seluruh pohon (akar subpohon pada dan di bawah mib-2 selalu diblokir); pengujian langsung titik tunggal menggunakan kredensial profil perangkat (tanpa pengisian manual), dan klasifikasi kegagalan untuk OID salah/kena daftar hitam dicatat apa adanya.
- Mengunggah paket MIB = mengunggah ulang versi baru saat peningkatan; versi lama dipertahankan. Pohon OID dibangun dari hasil kompilasi, membedakan skalar/tabel dengan INDEX ditampilkan segmen demi segmen; akhiran instans skalar .0 selalu ada.
- Dengan perpustakaan MIB kosong, impor berkas di atas (.mib/.my/.txt atau .zip), atau daftarkan direktori melalui "Pindai sumber" — pemindaian melihat pratinjau dulu dan hanya menelan setelah konfirmasi; klik kartu paket versi untuk detail tingkat berkas dan celah.

</details>

<a id="sec-templates"></a>
<details>
<summary><b>Aset templat (pensiun)</b></summary>

- Halaman hanya mendaftar, tidak pernah merender, dengan nol referensi ke sistem templat pembuatan konfigurasi/wizard; entri bilah sisi dan halaman dihapus. Tabel registri backend dan API tetap apa adanya (0 baris); memulihkannya membutuhkan proyek baru.

</details>

<a id="sec-quality"></a>
<details>
<summary><b>Kualitas pengumpulan (/quality)</b></summary>


- Terhubung ke GET /api/quality/silent-devices dan POST /api/health/synthesis/run; keheningan dinilai sebagai sintesis empat sumber "sumber 4 kesegaran data" = down.
- Aturan: konsumsi putaran sintesis empat sumber terbaru, tanpa penilaian terpisah; daftar kosong ≠ tidak ada keheningan — tanpa catatan sintesis, available=false dan putaran sintesis kesehatan harus berjalan dulu.
- Instans komponen hening = telah di-deploy dengan bidang data sumber-3 down (up=0 terus-menerus melampaui siklus ambang); petunjuk seri hilang menggunakan ulang pemilih yang sudah dibuktikan selama sintesis (Detail.selector + samples=0), tanpa penilaian kueri kedua.
- Batas: kasus khusus penurunan jumlah sampel >30%, kasus khusus rollback sysUpTime dengan klasifikasi kegagalan terstruktur, dan penjadwalan periodik latar belum terhubung.

</details>

<a id="sec-logs"></a>
<details>
<summary><b>Log (/logs)</b></summary>


- Terhubung ke L1 POST /api/logs/search (platform / deployment / tugas, jendela waktu ≤90 hari, tingkat, AND multi-istilah, page_size ≤500, kursor keyset); pagar pemindaian platform≤20000 / deployment≤2000 / tugas≤20000.
- Batas (WP-08): sharding bulanan syslog perangkat dan FTS5 belum terhubung; filter device_id / group_id / severity_max / facility / program belum didukung untuk saat ini.

</details>

<a id="sec-events"></a>
<details>
<summary><b>Pusat peristiwa (/events)</b></summary>


- Pemfilteran dan paginasi hanya-baca; API tandai-sebagai-dibaca berada di luar kontrak saat ini. Bidang filter cocok dengan parameter API: kind (jenis peristiwa, mis. deploy_failed), severity (info/warn/error), read, from/to (jendela waktu).
- Sisi baca hanya membaca platform_events (deployment/cadangan/kesehatan dan peristiwa platform lainnya), terpisah ketat dari laporan pengisian Agent (agent_events), aliran tugas (task_events), dan SNMP Trap. Penghubungan produsen: mesin deployment (satu baris per kegagalan pesanan nyata), cadangan (satu baris masing-masing untuk sukses/gagal), sintesis kesehatan (satu baris per putaran selesai).

</details>

<a id="sec-audit"></a>
<details>
<summary><b>Audit (/audit)</b></summary>


- Log audit hanya-tambah: API kueri tidak memiliki entri pembaruan/penghapusan, dan halaman ini tidak memiliki entri edit.
- Cakupan tercatat: pembuatan pesanan dan transisi status, pengiriman dan adopsi konfigurasi, pemrofilan/rotasi/inspeksi kredensial, pemensiunan instans dan rollback seluruh grup, konfirmasi operasi risiko tinggi, persenjataan cadangan dan pemulihan, masuk dan perubahan akun — semua operasi tulis diaudit penuh (siapa, kapan, pada objek apa, apa yang dilakukan, hasil).
- Penggunaan: filter berdasarkan jenis objek (mis. host / deploy_order / credential) dan tindakan, halaman kembali melalui waktu; ekspor hasil filter saat ini untuk retensi atau pengiriman audit. Audit adalah permukaan bukti hanya-baca: tidak ada operasi bisnis pada halaman yang menulis ulang baris audit yang ada.

</details>

<a id="sec-tasks"></a>
<details>
<summary><b>Pusat tugas dan detail tugas (/tasks)</b></summary>


- Tugas diantrekan oleh mesin eksekusi; saat eksekutor dimulai ulang, rekonsiliasi awal menilai tugas sisa ke status terminal; sumber peristiwa task_events (seq monoton), koneksi ulang mengisi berdasarkan last_seq.

</details>

<a id="sec-setup"></a>
<details>
<summary><b>Peluncuran pertama (/setup)</b></summary>


- Dua langkah: tetapkan kunci master platform → buat akun admin. Fitur lain tidak tersedia hingga keduanya selesai; sesudahnya entri wizard ini tutup permanen dan Anda mendarat di ringkasan.
- Teks biasa kunci master ditampilkan hanya sekali: ekspor dan simpan segera, disimpan terpisah dari cadangan; kehilangannya membuat kredensial tidak dapat dipulihkan.

</details>

<a id="sec-settings"></a>
<details>
<summary><b>Pengaturan (/settings)</b></summary>


- Operasi tulis terhubung: buat cadangan POST /api/backups, persenjataan pemulihan POST /api/backups/:id/restore (berhenti-dan-tukar berkas), buat/edit/nonaktifkan akun POST/PUT/DELETE /api/users.
- Kode konfirmasi operasi risiko tinggi (kartu "Kode konfirmasi operasi risiko tinggi" pada halaman pengaturan): dalam mode tanpa-masuk, operasi risiko tinggi seperti pemensiunan, rollback seluruh grup, rollback konfigurasi, dan pemulihan cadangan memerlukan kode konfirmasi sekunder (menjaga terhadap salah panggil skrip). Kode dikonfigurasi sisi server oleh pen-deploy (MIBUI_DANGER_CONFIRM_CODE); memasukkannya pada halaman pengaturan menyimpannya hanya dalam sesi halaman ini (dibersihkan saat tutup), dan dilampirkan otomatis saat mengeksekusi operasi risiko tinggi.
- Aturan pemulihan cadangan: pemulihan = berhenti-dan-tukar berkas. API memverifikasi sha256, mengambil otomatis cadangan pra-pemulihan, menghasilkan skrip pemulihan, dan menetapkan status menunggu-pemulihan; pertukaran berkas dan memulai ulang dilakukan oleh skrip saat berhenti. Berkas kunci master tidak dikemas ke dalam cadangan (dekripsi kredensial setelah pemulihan bergantung pada kunci master asli, yang harus disimpan terpisah dari cadangan).
- Cadangan terjadwal (kartu "Cadangan terjadwal dan direktori cadangan" halaman pengaturan): snapshot DB platform pada interval, hanya mempertahankan N terbaru; dengan "cadangan otomatis sebelum tindakan besar" menyala, cadangan diambil otomatis sebelum pemesanan deployment / rollback seluruh pesanan / eksekusi pencopotan; pemulihan satu klik = setelah persenjataan, platform menukar DB otomatis pada awal berikutnya (cadangan pra otomatis dulu), dan persenjataan dapat dicabut (DELETE /api/backup-restore/pending). Tiga aturan cadangan: cadangan terjadwal dan pra-tindakan hanya mempertahankan N terbaru, yang lebih lama terhapus otomatis; cadangan manual dan pra-pemulihan tidak pernah terhapus otomatis. Pengaturan cadangan itu sendiri berada di DB platform, sehingga memulihkan cadangan lama juga memulihkan pengaturan saat itu.
- Batas: penyimpanan pengaturan global SPEC B15 (ambang/konkurensi/retensi/health_policies) dan ekspor/rotasi kunci master mandiri belum terhubung.

</details>

<a id="sec-backup"></a>
<details>
<summary><b>Cadangan dan pemulihan (halaman pengaturan)</b></summary>


- Tiga jenis cadangan: **cadangan terjadwal** (kartu "Cadangan terjadwal dan direktori cadangan" halaman pengaturan, snapshot DB platform pada interval), **cadangan pra-tindakan** (diambil otomatis sebelum tindakan besar seperti pemesanan pemasangan / rollback seluruh pesanan / pencopotan / pembaruan konfigurasi; kegagalan cadangan menolak pesanan, lihat Pusat deployment), **cadangan manual** ("Buat cadangan" dalam daftar cadangan). Plus **cadangan pra-pemulihan**: diambil otomatis ketika persenjataan pemulihan dieksekusi.
- Retensi: cadangan terjadwal dan pra-tindakan masing-masing hanya mempertahankan N terbaru (dapat diubah dalam kartu pengaturan; nilai platform saat ini 1), yang lebih lama terhapus otomatis; cadangan manual dan pra-pemulihan tidak pernah terhapus otomatis — bersihkan manual dalam daftar cadangan.
- Pemulihan = persenjatai pertukaran DB: mengklik "Pulihkan" pada baris cadangan mempersenjatainya — API memverifikasi sha256 cadangan, mengambil otomatis cadangan pra-pemulihan, menghasilkan skrip pemulihan, dan menetapkan status "menunggu pemulihan"; pertukaran berkas sebenarnya terjadi pada awal platform berikutnya saat berhenti (berhenti-dan-tukar), sesudahnya platform berada dalam status saat cadangan. Persenjataan dapat dicabut (DELETE /api/backup-restore/pending); setelah pencabutan awal berikutnya masuk DB yang ada seperti biasa. Seluruh pemulihan diaudit dan dicatat sebagai peristiwa platform.
- Kunci master tidak dikemas ke dalam cadangan: cadangan hanya memuat DB platform; dekripsi kredensial setelah pemulihan bergantung pada berkas kunci master asli, yang harus disimpan terpisah dari cadangan (lihat "Peluncuran pertama"). Pengaturan cadangan berada di DB platform, sehingga memulihkan cadangan lama juga memulihkan pengaturan cadangan saat itu.

</details>

<a id="sec-version-tool"></a>
<details>
<summary><b>Alat pengisian digest versi (perintah ops)</b></summary>


- Baris digest_pending dalam versi komponen dapat diisi luring dengan alat: backend/cmd/digestfill menghitung sha256 dari sumber resmi dan mendaftarkannya (hanya digest yang benar-benar dihitung alat yang ditulis; jika tidak dapat menghitung, baris tetap menunggu — tidak pernah dibuat-buat).

</details>

<a id="sec-datasources"></a>
<details>
<summary><b>Sumber data (halaman "Sumber data" grup Ops)</b></summary>


- Sumber data adalah entitas kelas satu: nama, jenis (VictoriaMetrics/Prometheus/VictoriaLogs/Loki), alamat kueri, alamat tulis, autentikasi, catatan. Dua asal:
  - **Pendaftaran eksternal**: "Tambah sumber data" pada halaman sumber data mendaftarkan sumber data eksternal yang ada; untuk jenis metrik, alamat tulis kosong diturunkan dari alamat kueri + /api/v1/write. Ia diperiksa sekali segera setelah pendaftaran.
  - **Di-deploy platform**: vmauth, VictoriaMetrics simpul tunggal, vmselect, vminsert, Prometheus, VictoriaLogs, dan Loki yang di-deploy platform mendaftar otomatis setelah deployment (asal ditandai "di-deploy platform"), dengan alamat mengikuti titik akhir instans; baris semacam itu hanya catatannya yang dapat diedit dan tidak dapat dihapus di sini (dihapus otomatis bersama pencopotan instans).
- Status hanya diturunkan dari pemeriksaan: tersedia (kueri waktu nyata/titik akhir kesehatan diperiksa tembus), belum terkonfirmasi (belum diperiksa, atau titik akhir memerlukan autentikasi — pemeriksaan tidak membawa kredensial, status tetap abu-abu), tidak terjangkau (pemeriksaan gagal, alasan dicatat). Platform menyinkronkan + memeriksa setiap 2 menit; halaman menawarkan "Sinkronkan dan periksa" manual atau "Periksa" per baris.
- Penggunaan: target tulis vmagent, sumber data vmalert, dan sumber data metrik/log grafana semuanya memilih dari satu daftar ini ("tautkan sumber data" pada langkah konfigurasi wizard deployment). Jika tidak ada sumber data yang cocok dalam pemilih, klik "Tambah sumber data" untuk mendaftarkan yang eksternal yang ada di tempat; ia memilih otomatis dan menyimpan tautan, tanpa perlu meninggalkan wizard.
- vmagent tidak lagi dilengkapi paksa victoria-metrics: men-deploy vmagent hanya memasang dirinya; target tulis dipilih dari sumber data pada langkah konfigurasi, atau bawaan templat (loopback host tunggal) berlaku, dan tautan dapat ditambahkan kemudian dalam manajemen konfigurasi diikuti deployment ulang.
- Batas: sumber data yang ditempati tautan komponen tidak dapat dihapus (lepas tautan dulu); remoteWrite/remoteRead vmalert tidak mengikuti tautan sumber data (dalam bentuk kluster, penulisan kembali status menggunakan bidang tulis, rekan yang berbeda dari bidang kueri); tautan sumber data grafana berlaku melalui berkas penyediaan yang ditulis pada saat deployment grafana — setelah mengubah tautan, deploy ulang grafana.

</details>

<a id="sec-panel-builder"></a>
<details>
<summary><b>Pembuat panel (halaman "Pembuat panel" grup Ops)</b></summary>



- Penggunaan: beri nama build → pilih sumber data metrik terdaftar → pilih data → "Hasilkan panel" → "Pratinjau" untuk melihat grafik → "Simpan build" → di bawah "Kirim ke Grafana", pilih instans grafana target dan kredensial, baca dan pilih sumber datanya → "Kirim". Build dapat diedit ulang dan dikirim ulang, menimpa dashboard yang sama berdasarkan uid yang sama tanpa duplikat.
- Dua cara memilih data: ① metrik komponen — daftar metrik dikueri langsung dari sumber data terpilih dikelompokkan berdasarkan job (nama job scrape platform adalah nama komponen); cukup centang nama metrik. ② metrik perangkat SNMP — pilih perangkat, lalu centang OID dari tabel pemetaan panel MIB (tabel dan konstruksi yang sama dengan generator panel perangkat panelgen).
- PromQL disusun oleh platform: metrik polos sebagai `metric{job="component"}`; penghitung (`*_total`/`*_count`) dibungkus otomatis dalam `rate(...[4m])` (jendela diturunkan dari interval scrape 60 detik); panel SNMP disusun berdasarkan bentuk tabel pemetaan (kelas laju rate×8, kelas status nilai mentah dengan nama enum diterjemahkan). Setiap panel dalam daftar menampilkan PromQL akhirnya.
- Pratinjau: platform menjalankan query_range langsung terhadap sumber data; panel tanpa data atau sumber data yang tidak dapat diperiksa menyatakan alasannya per panel — tanpa grafik kosong. Sebelum pengiriman, platform menjalankan satu kueri instan per panel lagi; panel mana pun tanpa data memblokir seluruh pesanan berdasarkan nama — grafik kosong tidak pernah dikirim.
- Batas: pemeriksaan data pratinjau dan pra-pengiriman tidak membawa kredensial sumber data (aturan yang sama dengan pemeriksaan) — jika titik akhir sumber data memerlukan autentikasi, kesalahan dilaporkan apa adanya; pengiriman melalui API Grafana target dengan kredensial yang dipilih dari brankas kredensial (kunci API atau "pengguna:sandi"). Panel SNMP mensyaratkan data perangkat sudah berada di sumber data terpilih (vmagent men-scrape snmp-exporter dan menulisnya); jika tidak pratinjau menampilkan tanpa data dan pengiriman diblokir — perilaku yang diharapkan, bukan kesalahan. Paket panel perangkat (pengiriman panel perangkat pada halaman MIB) adalah kanal yang ada terpisah yang hidup berdampingan dengan pembuat.
- Aturan judul: judul panel Grafana hanya membawa nama semantik (nama makna bisnis metrik), tidak pernah nama perangkat/objek — nama objek masuk legenda dan deskripsi panel; satu-satunya pengecualian adalah panel objek tunggal, berjudul "nama semantik · nama objek" (nama semantik dulu). Judul dan deskripsi dashboard membawa daftar objek terpilih. Pratinjau dalam platform dua baris (nama objek abu-abu kecil + nama semantik terang), yang tidak bertentangan dengan aturan sisi Grafana.
- Presentasi multi-perangkat: metrik yang sama di beberapa perangkat bergabung menjadi satu grafik (legenda membedakan perangkat), tidak pernah satu grafik per perangkat; dengan banyak perangkat grafik hanya menggambar kurva TopN, sisanya dicantumkan dalam deskripsi panel, dan penelusuran perangkat tunggal menggunakan kanal panel perangkat.

</details>

<a id="sec-states"></a>
<details>
<summary><b>Empat warna status</b></summary>


- OK (hijau) / peringatan (kuning) / abnormal (merah) / tidak diketahui (abu-abu); legenda tidak diubin di halaman mana pun — arahkan kursor ke lencana status mana pun untuk melihat referensi empat warna. Tidak diketahui selalu abu-abu; platform tidak pernah mencat tidak diketahui hijau.

</details>

</details>
