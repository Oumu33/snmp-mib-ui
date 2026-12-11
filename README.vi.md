[简体中文](README.md) | [English](README.en.md) | [繁體中文](README.zh-TW.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Español](README.es.md) | [Français](README.fr.md) | [Deutsch](README.de.md) | [Português](README.pt.md) | [Русский](README.ru.md) | [العربية](README.ar.md) | [हिन्दी](README.hi.md) | [Bahasa Indonesia](README.id.md) | **Tiếng Việt** | [ไทย](README.th.md)

# mibui-fusion — Nền tảng giám sát SNMP

**Nền tảng giám sát SNMP với MIB/OID là đối tượng hạng nhất.**

Đưa thiết bị vào hệ thống và thu thập dữ liệu, triển khai và phân phối cấu hình cho các thành phần giám sát qua hai kênh (systemd / Docker), triển khai cụm, biểu đồ quan hệ và tổng hợp tình trạng sức khỏe — từ khi nhập MIB của nhà cung cấp đến khi xem biểu đồ trong Grafana, mà không cần viết tay một dòng cấu hình thu thập nào. Cả 29 thành phần đã đăng ký đều triển khai được (Topology Exporter và Redfish Exporter dùng kênh systemd và được đăng ký ở trạng thái chờ hiệu chuẩn sản xuất); topology và redfish-exporter chạy qua systemd (artifact chính thức đã đăng ký và đã kiểm chứng bằng triển khai thực tế; không có image Docker chính thức, đã đóng theo chính sách).

[![GitHub stars](https://img.shields.io/github/stars/Oumu33/snmp-mib-ui?style=flat-square&logo=github)](https://github.com/Oumu33/snmp-mib-ui)
![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)
![Thành phần](https://img.shields.io/badge/Th%C3%A0nh%20ph%E1%BA%A7n-29-7c3aed?style=flat-square)
![Bộ máy cấu hình](https://img.shields.io/badge/B%E1%BB%99%20m%C3%A1y%20c%E1%BA%A5u%20h%C3%ACnh-3-059669?style=flat-square)

![Biểu đồ quan hệ](docs/images/graph.png)

*Biểu đồ quan hệ (trang cốt lõi): biểu đồ thành phần được tạo tự động từ các lần triển khai, liên kết và trạng thái thu thập thực tế. Ai thu thập ai, ai ghi vào kho lưu trữ nào, và liên kết nào chưa rõ — nhìn là thấy ngay. Trạng thái chưa rõ không bao giờ được tô xanh.*

## Cách hoạt động

![Kiến trúc](docs/images/architecture.svg)

1. **Đưa vào hệ thống và chọn**: đăng ký thiết bị và thông tin xác thực, nhập MIB của nhà cung cấp. Việc chọn OID mặc định phân tích trực tiếp từ MIB; ánh xạ ngữ nghĩa chỉ đóng vai trò tăng cường, không bao giờ là điều kiện bắt buộc.
2. **Đo trước, tạo sau**: trình hướng dẫn cấu hình kiểm tra từng OID trên thiết bị thật; chỉ những OID trả về giá trị mới được chọn. OID lỗi được giữ lại hoặc loại bỏ một cách rõ ràng — nếu không qua kiểm tra, sẽ không tạo cấu hình từ chúng.
3. **Tạo cấu hình**: ba bộ máy tạo snmp.yml và cấu hình scrape của vmagent thành một cặp, dựa trên lựa chọn và liên kết. Đích ghi được viết ngay vào cấu hình, không ẩn trong cờ triển khai.
4. **Gộp, phân phối, triển khai**: cấu hình được gộp, không bao giờ ghi đè. 29 thành phần đã đăng ký triển khai qua systemd / Docker; Agent trên máy chủ chỉ ghi tệp, tải lại và báo cáo theo từng đơn.
5. **Vẽ biểu đồ và tổng hợp**: trình tạo panel tự động cấu hình biểu đồ theo ngữ nghĩa và phân phối tới Grafana; nền tảng liên tục thăm dò các thành phần và nguồn dữ liệu, đồng thời tổng hợp trang tổng quan và biểu đồ quan hệ.

## Ảnh chụp màn hình

### Tổng quan nền tảng

![Tổng quan nền tảng](docs/images/overview.png)

*Các bộ đếm toàn cục, panel tình trạng sức khỏe và các lần triển khai/bất thường gần đây trên một màn hình, tất cả được tổng hợp từ thăm dò trực tiếp, kèm mốc thời gian dữ liệu ở phía trên.*

### Biểu đồ quan hệ

![Biểu đồ quan hệ](docs/images/graph.png)

*Lớp thành phần / lớp topo thiết bị / lớp phủ; mỗi cạnh tương ứng với một liên kết hoặc quan hệ thu thập thực tế.*

### Trình hướng dẫn triển khai

![Trình hướng dẫn triển khai](docs/images/deploy-wizard.png)

*Chọn thành phần, phiên bản, máy chủ và chế độ, sau đó xác nhận tệp cấu hình trong trình chỉnh sửa đã kết xuất trước khi đặt đơn.*

### Trình hướng dẫn tạo cấu hình

![Trình hướng dẫn tạo cấu hình](docs/images/config-gen.png)

*Tám bước để tạo cấu hình: tóm tắt, kết quả kiểm tra hợp lệ và bản xem trước toàn bộ snmp.yml trên một màn hình; phân phối diễn ra sau khi phiên bản được lưu.*

### Triển khai cụm

![Triển khai cụm](docs/images/cluster.png)

*Chọn máy chủ, gán vai trò và đặt đơn trên một màn hình; trạng thái nhóm chỉ theo kiểm chứng trực tiếp, và khôi phục chỉ được đánh dấu sau khi kiểm tra dừng và làm trống thực tế.*

### Trình tạo panel

![Trình tạo panel](docs/images/panel-builder.png)

*Chọn nguồn dữ liệu và thiết bị, đánh dấu vài chỉ số, và nhận ngay biểu đồ thật (tổng hợp / top 10 / danh sách / tường trạng thái), rồi phân phối tới Grafana.*

> Chính sách giảm tải giao diện: tài liệu hướng dẫn nằm trong README này; giao diện chỉ giữ lại chính các thao tác, không có tường chữ giải thích — các trang chỉ giữ nhãn trường, tiêu đề bước và mẹo ⓘ nhấp để mở.

## Triển khai

### Cách 1: Docker (khuyến nghị)

Một container phục vụ cả UI và API trên cổng 3001; dữ liệu nằm trong volume có tên `mibui-data`.

Image được phát hành lên Alibaba Cloud Container Registry (thuận tiện khi kéo từ Trung Quốc). Chọn lệnh phù hợp với kiến trúc máy của bạn và chạy trực tiếp (không cần clone repo):

**x86_64 (amd64, PC / máy chủ thông thường):**

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped evans743/snmp-mib-ui:latest-amd64
```

**ARM64 (Raspberry Pi / máy chủ ARM / Apple Silicon):**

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


Lưu ý: `latest` / `v3.0.0` là manifest đa kiến trúc; Docker cũng sẽ tự động kéo đúng kiến trúc. Thẻ theo phiên bản cho từng kiến trúc hoạt động tương tự: `v3.0.0-amd64`, `v3.0.0-arm64`.

Hoặc dùng compose (lưu nội dung sau thành `docker-compose.yml`, rồi chạy `docker compose up -d`):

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

Để build tại máy: clone repo này, chú thích dòng `image:` trong `docker-compose.yml`, bỏ chú thích `build: .`, rồi chạy `docker compose up -d --build`.

Mở `http://<host>:3001`. Lần khởi chạy đầu tiên có trình hướng dẫn hai bước: đặt khóa chính → tạo tài khoản quản trị, rồi đăng nhập. Dữ liệu được lưu bền trong volume `mibui-data` (`/app/data` trong container, gồm `platform.db`, khóa chính `master.key`, bản sao lưu và artifact triển khai); khởi động lại/nâng cấp container vẫn giữ dữ liệu. `docker compose down` giữ volume; chỉ `docker compose down -v` mới xóa sạch.

Biến môi trường tùy chọn (trong mục `environment` của `docker-compose.yml`):

- `MIBUI_VERIFY_VM_BASE_URL`: URL gốc của VictoriaMetrics (nguồn bằng chứng cho phán quyết triển khai), mặc định `http://127.0.0.1:8428`; nếu VM chạy trên máy chủ, dùng `http://host.docker.internal:8428`.
- `TZ`: múi giờ; mặc định theo thiết lập của image, `Asia/Shanghai` trong ví dụ compose.

Để đổi cổng, sửa phía bên trái của `ports` trong `docker-compose.yml` (ví dụ `"8080:3001"`).

### Cách 2: Build từ mã nguồn

Yêu cầu Go 1.26 và Node 22.

```bash
cd frontend && npm ci && npm run build && cd ..
cd backend && go build -o server ./cmd/server && cd ..
mkdir -p run && cp backend/server run/ && cp -r backend/migrations backend/seed run/
mkdir -p run/configs && cp deploy/server.docker.yaml run/configs/server.yaml
cp -r frontend/dist run/web
cd run && MIBUI_WEB_ROOT=$PWD/web ./server
```

Mở `http://<host>:3001` và hoàn thành cùng hai bước khởi chạy đầu tiên. Dữ liệu nằm trong `data/` dưới thư mục chạy (`platform.db`, khóa chính, bản sao lưu, artifact) — hãy sao lưu toàn bộ thư mục. Địa chỉ lắng nghe, đường dẫn dữ liệu, v.v. được đặt trong `configs/server.yaml`.

## Tài liệu tính năng

<details>
<summary><b>Tài liệu tính năng (nhấp để mở tất cả các mục)</b></summary>

### Mục lục

- [Biểu đồ quan hệ (/)](#sec-graph)
- [Trình hướng dẫn triển khai (/deploy-wizard)](#sec-deploy-wizard)
- [Liên kết thành phần một chạm (bước cấu hình của trình hướng dẫn triển khai)](#sec-links)
- [Quản lý cấu hình (/config-management)](#sec-config-management)
- [Trình hướng dẫn tạo cấu hình (/config) — ba bộ máy, tám bước](#sec-config-gen)
- [Tổng quan nền tảng (/overview)](#sec-overview)
- [Trung tâm triển khai (/deploy-center)](#sec-deploy-center)
- [Triển khai cụm (/cluster-deploy)](#sec-cluster)
- [Triển khai nhóm Nightingale (khóa thành phần: nightingale)](#sec-nightingale)
- [Máy chủ và chi tiết máy chủ (/hosts)](#sec-hosts)
- [Thiết bị (/devices)](#sec-devices)
- [Đăng ký thành phần và phiên bản (bước 2 của trình hướng dẫn triển khai)](#sec-components)
- [Prometheus (khóa thành phần: prometheus)](#sec-prometheus)
- [Categraf (khóa thành phần: categraf)](#sec-categraf)
- [Gói panel thành phần nền tảng Grafana (tự động phân phối cùng grafana)](#sec-grafana-pack)
- [Thông tin xác thực (/credentials)](#sec-credentials)
- [Thư viện MIB và cây OID (/mib-library, /mib-oid)](#sec-mib)
- [Tài sản mẫu (đã ngừng dùng)](#sec-templates)
- [Chất lượng thu thập (/quality)](#sec-quality)
- [Nhật ký (/logs)](#sec-logs)
- [Trung tâm sự kiện (/events)](#sec-events)
- [Kiểm toán (/audit)](#sec-audit)
- [Trung tâm tác vụ và chi tiết tác vụ (/tasks)](#sec-tasks)
- [Khởi chạy lần đầu (/setup)](#sec-setup)
- [Cài đặt (/settings)](#sec-settings)
- [Sao lưu và khôi phục (trang cài đặt)](#sec-backup)
- [Công cụ bổ sung digest phiên bản (lệnh vận hành)](#sec-version-tool)
- [Nguồn dữ liệu (trang "Nguồn dữ liệu" trong nhóm Vận hành)](#sec-datasources)
- [Trình tạo panel (trang "Trình tạo panel" trong nhóm Vận hành)](#sec-panel-builder)
- [Bốn màu trạng thái](#sec-states)

Mỗi mục mặc định thu gọn; nhấp để đọc đầy đủ.

<a id="sec-graph"></a>
<details>
<summary><b>Biểu đồ quan hệ (/)</b></summary>



- Nhấp vào nút / cạnh / nhóm máy chủ để xem chi tiết; màu xám = trạng thái chưa rõ, và chưa rõ không bao giờ được tô xanh.
- Các cạnh đến từ đăng ký thực tế: quan hệ triển khai instance và các liên kết được lưu bởi "liên kết thành phần một chạm" tự động tạo thành biểu đồ. Khi đối tác bị gỡ cài đặt hoặc địa chỉ thay đổi, cạnh và liên kết được đánh dấu stale kèm lý do, không bao giờ giữ lại âm thầm.

</details>

<a id="sec-deploy-wizard"></a>
<details>
<summary><b>Trình hướng dẫn triển khai (/deploy-wizard)</b></summary>



- Sáu bước: chọn thành phần → chọn phiên bản → chọn máy chủ → chế độ triển khai → tệp cấu hình → xem trước và đặt đơn. Việc thực thi triển khai đã mở.
- Bước phiên bản dùng VersionPicker toàn nền tảng: chọn từ danh sách thả xuống, không gõ tay số phiên bản. Các tùy chọn là những phiên bản đã khóa kèm bằng chứng trong sổ đăng ký phiên bản (phiên bản + nguồn chính thức + sha256, khớp với sổ prep); tập rỗng được hiển thị nguyên trạng.
- Bước cấu hình hiển thị toàn bộ đầu ra của configgen, có thể chỉnh sửa qua kênh bản nháp của nền tảng kèm kiểm tra hợp lệ; đó là cùng một hàng config_versions được đơn ghim — frontend không bao giờ tự lắp bản sao riêng.
- Khóa idempotency của đơn là hash của kế hoạch; dry_run là kiểm tra trước thực tế, execute là thực thi thực tế.
- Chế độ mẫu (hộp kiểm ở bước máy chủ): không chọn máy chủ nào và tạo cấu hình "phiên bản mẫu, không gắn với máy chủ nào" từ mặc định của nền tảng, để xem trước/chỉnh sửa mẫu trước. Phiên bản mẫu không thể phân phối trực tiếp; bật nó sẽ xóa các máy chủ đã chọn, và chọn bất kỳ máy chủ nào sẽ thoát chế độ mẫu.
- Đăng ký artifact khi thực thi: thành phần systemd phải đăng ký từng artifact cục bộ (đường dẫn phải nằm trong thư mục artifact của nền tảng); với thành phần chế độ docker, image chính là artifact (được kiểm chứng theo digest đã khóa), không cần đăng ký.
- Đơn dry_run không ghi gì xuống đĩa (bước cấu hình hiển thị skipped rõ ràng); đối chiếu hash trên đĩa xuất hiện trong biên nhận đơn execute.
- Bước thành phần: đánh dấu một thành phần sẽ tự động bao gồm mọi phụ thuộc; từ chối phụ thuộc trong khi thiếu chúng sẽ bị API xem trước chặn.
- Bước máy chủ: chỉ máy chủ đã đưa vào hệ thống mới chọn được; máy chủ chưa đưa vào/đã ngừng dùng bị chặn.
- Bước chế độ: với mỗi thành phần, chọn systemd hoặc docker; chế độ khác nhau nghĩa là kế hoạch khác nhau. Image Docker triển khai qua compose theo digest đã khóa. "Detect Docker" thăm dò trực tiếp và ghi ngược vào hồ sơ máy chủ, và kiểm tra trước triển khai sẽ thăm dò lại.
- Bước xem trước/đặt đơn: đơn cài đặt mang theo phiên bản đã cố định ở bước cấu hình — thành phần không sửa dùng bản gốc đã tạo, thành phần đã sửa dùng bản nháp đã kiểm tra hợp lệ.
- Bước thành phần là lưới ô: tất cả thành phần trên một màn hình (chỉ tên), nhấp vào ô để bật/tắt; thành phần chưa đăng ký hiển thị dạng ô bị vô hiệu hóa.
- Tăng tốc kéo image (hai lớp): ① tiền tố image (Cài đặt "Tăng tốc kéo image", chỉ quản trị viên): registry chính thức luôn là mặc định và nguồn sự thật; bạn có thể đặt một tiền tố registry mirror, hoặc để trống để kéo trực tiếp từ nguồn chính thức. Khi có tiền tố, việc kéo thử tiền tố trước và vẫn kiểm chứng theo digest đã khóa (không khớp = từ chối); nếu tiền tố thất bại hoặc digest không khớp, nó tự động quay về nguồn chính thức. Nền tảng không kèm sẵn địa chỉ mirror công cộng nào. ② làm nóng trước cho đơn: sau khi đơn triển khai execute được tạo, nền tảng kéo trước các image cần thiết, theo digest đã khóa, tới từng máy chủ đích, để bước triển khai chính thức trúng bản cục bộ. Kết quả làm nóng trước được ghi trong sự kiện tác vụ của đơn; làm nóng trước thất bại không chặn đơn (bước chính thức tự kéo lại); đơn kiểm tra trước dry_run không làm nóng trước.

</details>

<a id="sec-links"></a>
<details>
<summary><b>Liên kết thành phần một chạm (bước cấu hình của trình hướng dẫn triển khai)</b></summary>


- Các trường cần địa chỉ đối tác trong cấu hình (loại "bước nhảy tiếp theo" trong panel bên phải của trình hướng dẫn) không còn cần điền tay: dưới trường, "Liên kết thành phần đã triển khai" liệt kê các đối tác đã triển khai trên nền tảng (thành phần @ máy chủ + địa chỉ đầy đủ sẽ được ghi). Đánh dấu một đối tác và nhấp "Lưu liên kết và viết lại cấu hình"; nền tảng lắp địa chỉ từ máy chủ và cổng đã đăng ký của đối tác rồi viết lại toàn bộ cấu hình. Sau đó lưu bản nháp, kiểm tra hợp lệ và đặt đơn như thường — không cần động vào tệp cấu hình.
- Chỉ đối tác ở trạng thái đang chạy mới chọn được; đối tác có trạng thái bất thường hoặc thiếu endpoint (máy chủ không có IP quản trị, thành phần không có cổng đã đăng ký) bị làm xám kèm lý do. Trường chọn nhiều: ghi từ xa của vmagent (nhiều đối tác, nhiều cờ), storageNode của vminsert/vmselect (nối bằng dấu phẩy); phần còn lại chọn một.
- Đối tác đã liên kết được liệt kê dưới trường và có thể hủy liên kết từng cái: sau khi hủy, cấu hình được viết lại từ các đối tác còn lại; hủy tất cả sẽ khôi phục giá trị trước khi liên kết.
- Liên kết được lưu và tự động đi vào biểu đồ quan hệ (cạnh liên kết). Khi đối tác đổi máy chủ/cổng hoặc bị gỡ cài đặt, liên kết cũ bị gắn cờ "địa chỉ đã thay đổi / đối tác đã mất" thay vì âm thầm trỏ tới địa chỉ cũ — chọn lại và lưu để cập nhật cấu hình thành địa chỉ hiện tại.
- Liên kết theo từng máy chủ đơn lẻ: khi trình hướng dẫn chọn nhiều máy chủ, hãy triển khai theo từng máy chủ trước, rồi liên kết trong trình hướng dẫn một máy chủ.
- Các trường hiện có thể liên kết: remote_write của vmagent/alloy (đối tác vmauth, victoria-metrics, vminsert), output của telegraf (victoria-metrics, vmauth), push của promtail (loki, victoria-logs), storageNode của vminsert/vmselect (vmstorage).
- Ghi từ xa của vmagent là ngoại lệ (liên kết dạng cờ): vmagent chỉ tuân theo cờ khởi động và bộ phân tích cấu hình scrape của nó từ chối rõ ràng mục remote_write — liên kết chỉ được lưu, tệp cấu hình không bị động vào, và khi triển khai docker nền tảng tạo các cờ -remoteWrite.url từ liên kết vào đối số container; sau khi đổi liên kết, hãy triển khai lại vmagent để áp dụng. Trạng thái liên kết đi vào hash kế hoạch, nên đặt đơn lại sau khi đổi liên kết không bị phát lại idempotent nuốt mất. Dưới kênh systemd, cờ của vmagent nằm trong tệp unit; điều này sẽ theo sau khi việc tạo unit bắt kịp.
- Dưới kênh docker, -storageNode của vminsert/vmselect cũng được nền tảng kết xuất lúc triển khai: giá trị đã liên kết nếu có liên kết storageNode, ngược lại là địa chỉ tới được của máy chủ đối tác (<IP quản trị của máy chủ>:8400/8401) — không còn là 127.0.0.1 không tới được trong container.

</details>

<a id="sec-config-management"></a>
<details>
<summary><b>Quản lý cấu hình (/config-management)</b></summary>


- Điểm vào độc lập (nhóm Vận hành): cấu hình của mọi thành phần đã triển khai được tự động đưa vào quản lý, kèm kiểm kê đầy đủ ngay màn hình đầu (máy chủ/thành phần/phiên bản hiện tại/trạng thái lệch/sức khỏe); instance hiện có có thể đưa vào bằng một chạm. Lệch "chưa rõ" nghĩa là chưa từng phân phối hoặc chưa đưa vào quản lý (không có phiên bản đang hoạt động để so sánh). "Đích liên kết" trong hàng là các tệp mang mà phiên bản thật được gắn lên (nhấp để quản lý; một tệp mang có thể chứa nhiều phiên bản).
- Thao tác trong hàng: xem lịch sử phiên bản, phân phối phiên bản đã chọn, kích hoạt đối chiếu lệch, tiếp nhận-và-xác nhận (khi trạng thái máy chủ khác nền tảng, xem diff trước, rồi quyết định tiếp nhận nó thành phiên bản nền tảng hoặc ghi đè bằng phân phối). Đối chiếu lệch chỉ so sánh hash tệp trên máy chủ với phiên bản đang hoạt động và đánh dấu — không bao giờ ghi đè. Tiếp nhận kéo tệp hiện tại của máy chủ về thành bản nháp nền tảng, trở thành phiên bản đang hoạt động khi xác nhận (tốt cho lần căn chỉnh đầu tiên sau khi đưa vào quản lý).
- Năm kiểm tra tự động chạy trước khi phân phối: hash nội dung khớp đối tượng đã kiểm tra hợp lệ, phiên bản đang hoạt động không bị người khác thay đổi, xác nhận khác biệt khi đường cơ sở không phải phiên bản đang hoạt động hiện tại, xác nhận hai lần với thay đổi loại bỏ module/xác thực, và phương thức áp dụng của thành phần đã được kiểm chứng. Bất kỳ kiểm tra nào thất bại cũng chặn kèm lý do liệt kê.
- Sau khi kênh triển khai hoàn tất, trạng thái đưa vào quản lý được ghi ngược tự động — không cần đăng ký thủ công.

</details>

<a id="sec-config-gen"></a>
<details>
<summary><b>Trình hướng dẫn tạo cấu hình (/config) — ba bộ máy, tám bước</b></summary>



Ba bộ máy thu thập (SNMP, Telegraf, Categraf) dùng chung một trình hướng dẫn tám bước với bước và quy tắc giống hệt nhau; chỉ hình dạng mục ghi ở bước 6 là khác:

1. **Chọn bộ máy và phiên bản thành phần**: chọn bộ máy (snmp / telegraf / categraf), rồi thành phần thu thập và phiên bản (danh sách thả xuống phiên bản = các phiên bản đã khóa trong sổ đăng ký). Với bộ máy snmp, vmagent được tự động đánh dấu và khóa làm thành phần đồng hành bắt buộc (snmp_exporter chỉ dịch, vmagent thực hiện scrape) và không thể bỏ chọn.
2. **Chọn thiết bị đích**: chọn nhiều thiết bị đã đưa vào hệ thống; thiết bị thiếu điều kiện tiên quyết để tạo bị làm xám kèm lý do (không có thông tin xác thực, không có instance thu thập sở hữu, v.v.) để thiết bị lỗi không bao giờ lọt vào quá trình tạo.
3. **Chọn module MIB**: các module áp dụng được liệt kê từ hợp của danh mục các thiết bị đã chọn (tính áp dụng = sổ đăng ký ngữ nghĩa × tập mặc định theo loại thiết bị; lldp_neighbor là trường hợp topo đặc biệt, chọn tham gia; module ups chỉ áp dụng cho device_type=ups; module tầng tài sản nằm ngoài tập polling, nhưng snmp.yml vẫn chứa đầy đủ chúng).
4. **Chọn OID / cột bảng**: danh mục MIB là hình chiếu của sổ đăng ký ngữ nghĩa; module ngoài bảng sẽ đóng chặt (fail closed). Bảng được chọn theo cột, và ifName luôn được bao gồm. Chọn nhanh danh mục OID nằm ở phía trên (lưu lượng giao diện / lỗi & rớt gói / trạng thái giao diện / CPU / cảm biến sức khỏe / hệ thống / tài sản / LLDP / UPS, khớp với các họ ngữ nghĩa); nhấp vào một danh mục sẽ chọn/bỏ chọn toàn bộ họ, đồng bộ hai chiều với lựa chọn từng mục.
5. **Kiểm chứng trực tiếp từng mục**: mọi mục đã chọn đều được thu thập thật (GET vô hướng, walk cột bảng giới hạn 20 hàng); chỉ mục có giá trị mới qua, mục lỗi mặc định bị loại (hoặc được giữ rõ ràng, đánh dấu user_kept_after_failed_test); toàn bộ kiểm tra được ghi kiểm toán. Điều kiện tạo: mỗi thiết bị×module có ít nhất 1 OID đã qua hoặc được giữ và một tập lựa chọn đã lưu; lựa chọn đang chờ trong module khác của thiết bị đã chọn sẽ chặn toàn bộ thiết bị đó; khi instance thu thập sở hữu khác nhau giữa các thiết bị, thiết bị đầu tiên thắng.
6. **Đích ghi và liên kết**: "ghi vào backend giám sát nào" được quyết định ở đây, không phải bởi cờ triển khai: chọn đích ghi từ danh sách nguồn dữ liệu (hoặc đối tác đã triển khai qua liên kết một chạm), và nền tảng kết xuất mục ghi vào đầu ra — bộ máy snmp kết xuất remoteWrite và đích scrape của vmagent, telegraf kết xuất [[outputs.*]], categraf kết xuất [[writers]]; khi không chọn, nó dùng mặc định của mẫu (loopback một máy chủ). Cả đích scrape và đích ghi đều nhìn thấy và chỉnh sửa được trong đầu ra.
7. **Tạo cấu hình**: theo từng bộ máy, một bản nháp config_versions được tạo (status=generated, không bao giờ thẳng tới đang hoạt động): bộ máy snmp tạo snmp.yml + cấu hình scrape của vmagent thành một cặp (kiểm tra đóng tham chiếu yêu cầu instance exporter đích đã có snmp.yml của module đó, nên snmp.yml trước); telegraf tạo cấu hình thu thập với inputs.snmp; categraf tạo mục writers của cấu hình chính cộng cấu hình plugin mang bên ngoài (conf/input.snmp/snmp.toml). Bản nháp có thể chỉnh sửa và kiểm tra hợp lệ thêm trong trình hướng dẫn triển khai.
8. **Phân phối**: năm kiểm tra trước phân phối (hash nội dung, phiên bản đang hoạt động không bị người khác thay đổi, xác nhận khác biệt không phải đường cơ sở, xác nhận hai lần thay đổi xóa/xác thực, kiểm chứng phương thức áp dụng), rồi cổng khóa ma trận áp dụng. Cấu hình scrape của vmagent không bị ghi đè toàn bộ — chỉ các mục job do nền tảng quản lý được thêm/cập nhật (nhận diện theo job_name); mọi job hiện có khác trên đích (kể cả viết tay) đều được giữ, tệp tại chỗ được sao lưu trước phân phối (5 bản gần nhất, luân phiên), và phân phối chỉ tính là đã áp dụng sau khi YAML hợp lệ + tải lại thành công. Sau khi áp dụng, phán quyết mặt dữ liệu quyết định (mọi instance đích up + mẫu nghiệp vụ đang tới). Thứ tự phân phối (bộ máy snmp): cấu hình scrape của vmagent trước, chờ nó áp dụng, rồi snmp.yml; phân phối ngược hoặc đồng thời bị chặn. Module chu kỳ chậm (lấy mẫu ≥300s) có cửa sổ phán quyết dựa trên chu kỳ riêng, và ghi chú phán quyết nói "chu kỳ chậm đang diễn ra" — đó là quy tắc chờ, không phải thất bại.

</details>

<a id="sec-overview"></a>
<details>
<summary><b>Tổng quan nền tảng (/overview)</b></summary>



- Một màn hình: bộ đếm trực tiếp và danh sách bất thường cho máy chủ/instance/đơn/lệch cấu hình/sao lưu, từ GET /api/overview (tổng hợp thật; trống khi không có dữ liệu, không bao giờ bịa).
- Thẻ "lệch cấu hình" nhảy tới trang quản lý cấu hình để xem chi tiết.

</details>

<a id="sec-deploy-center"></a>
<details>
<summary><b>Trung tâm triển khai (/deploy-center)</b></summary>


- Trung tâm triển khai chỉ làm "tiến độ + hồ sơ": danh sách đơn hiển thị số đơn, loại, đích (máy chủ · thành phần), thanh tiến độ trực tiếp (bước x/y, tự làm mới khi đang diễn ra, cùng thành phần với trang cụm), trạng thái và thời gian bắt đầu/kết thúc; thao tác hàng chỉ gồm chi tiết bước, thử lại bước thất bại và khôi phục toàn đơn. Đơn không được tạo ở đây: nâng cấp/cập nhật cấu hình/ngừng hoạt động đi qua thao tác cấp instance trong đăng ký máy chủ, cài đặt qua trình hướng dẫn triển khai, còn đầu ra cấu hình và đối chiếu lệch được xem/khởi động theo từng máy chủ trên trang chi tiết máy chủ.
- Phân phối phiên bản mà ma trận áp dụng chưa kiểm chứng (pending_verify) trả về 422.
- Khôi phục toàn đơn ("Khôi phục toàn đơn" trên hàng đơn): xem trước trước — theo từng máy chủ và thành phần, phiên bản/cấu hình nó sẽ quay về và lý do không khôi phục (không có phiên bản trước, thay đổi muộn hơn, v.v.); khi xác nhận, một đơn khôi phục được tạo và thực thi (POST /api/deploy-orders/:id/rollback). Đơn khôi phục tự nó không tự khôi phục.
- Nâng cấp kèm cấu hình: khi tạo đơn "nâng cấp" instance trong đăng ký máy chủ, bạn có thể mang theo lựa chọn cấu hình — bản xem trước nâng cấp liệt kê khác biệt mẫu mới so với cũ từng mục; đánh dấu khác biệt nào mang theo, không đánh dấu giữ giá trị cũ. Hai chế độ so sánh: ba chiều khi kết xuất mẫu gốc của cấu hình hiện tại truy vết được (tách chỉnh sửa thủ công khỏi thay đổi mẫu); hai chiều trong trường hợp còn lại (liệt kê mọi khác biệt giữa cấu hình hiện tại và mẫu mới, mặc định giữ nội dung hiện tại). Khi xác nhận, đơn nâng cấp được tạo: cấu hình mới được ghi sau khi hoán đổi binary và trước khi khởi động phiên bản mới, và chỉ trở thành đang hoạt động sau khi cả ba bước phán quyết qua; bất kỳ bước nào thất bại sẽ ghi ngược cấu hình cũ trước, rồi khôi phục binary cũ; nếu khôi phục thất bại, một đơn khôi phục toàn đơn được tạo tự động.
- Cổng sao lưu trước hành động: đơn cài đặt, khôi phục toàn đơn, vòng đời và cập nhật cấu hình thực hiện sao lưu nền tảng (loại "pre-action") trước khi tạo đơn execute; sao lưu thất bại từ chối đơn ngay (503 pre_action_backup_failed) — không bao giờ thực thi trong trạng thái lỗi. dry_run không kích hoạt nó.
- Mutex đang diễn ra cùng instance: nếu cùng thành phần trên cùng máy chủ đã có đơn cài đặt/nâng cấp/gỡ cài đặt đang diễn ra (chưa tới trạng thái cuối), tạo đơn mới cho cùng vị trí bị từ chối (409 order_inflight_conflict, nêu tên đơn đang diễn ra) — thành phần phụ thuộc cũng nằm trong bề mặt mutex (ví dụ khi đơn promtail đang diễn ra, phụ thuộc loki của nó không thể ngừng trước). Hãy tạo đơn sau khi đơn đang diễn ra kết thúc; gửi lại cùng kế hoạch vẫn đi qua phát lại idempotent và không phải xung đột; đơn dry_run không tham gia.
- Dự phòng mẫu cho cài đặt lần đầu không cấu hình: khi đơn cài đặt không mang phiên bản cấu hình, thành phần có mẫu trình hướng dẫn được ghi và phân phối cấu hình mặc định do nền tảng kết xuất (để container không crash-loop vì thiếu tệp cấu hình). Nếu tệp đã tồn tại trên máy chủ: giống hệt từng byte với mẫu hiện tại → chấp nhận như đã có; kết xuất mẫu nền tảng cũ chưa kích hoạt dưới quản lý phiên bản cấu hình → tự động làm mới thành mẫu hiện tại (biên nhận bước đánh dấu template_refreshed); cấu hình do người vận hành cung cấp và tệp dưới phiên bản đang hoạt động không bao giờ bị ghi đè.
- Gỡ cài đặt/ngừng hoạt động (ngừng dùng): việc ngừng instance đi qua đơn vòng đời; sau khi ngừng, việc đưa cấu hình vào quản lý thoát đồng bộ (đánh dấu đã ngừng trong danh sách quản lý cấu hình, không còn trong đối chiếu lệch).
- Báo cáo triển khai: sau khi mỗi đơn hoàn tất, báo cáo triển khai của nó (thành phần/máy chủ/phiên bản/tóm tắt kết quả) có thể xuất từ trung tâm triển khai.
- Đường dẫn artifact cho đơn vòng đời là bắt buộc lúc execute; sha256 được tính lúc tạo đơn và đối chiếu với digest đã khóa trong sổ đăng ký phiên bản.
- Khu vực tái chế (đích khôi phục): khôi phục toàn nhóm chạy theo nhóm trên trang triển khai cụm (kèm ngữ cảnh phán quyết toàn nhóm); gỡ cài đặt/ngừng dùng đi qua "Ngừng hoạt động" trên hàng instance trong đăng ký máy chủ (tùy chọn xóa cả dữ liệu); khôi phục phiên bản cấu hình chạy theo phiên bản trên trang quản lý cấu hình.
- Xem trước kế hoạch và đặt đơn cài đặt diễn ra trong trình hướng dẫn triển khai; xem trước kế hoạch không được lưu bền, và trang này không có danh sách kế hoạch lịch sử.
- Thao tác cấp instance (hàng mở rộng trong đăng ký máy chủ và bảng instance chi tiết máy chủ): mỗi hàng có "Nâng cấp", "Cập nhật cấu hình" và "Ngừng hoạt động" — nâng cấp chọn phiên bản đích từ sổ đăng ký (vô hiệu hóa kèm ghi chú "đã mới nhất" khi không có phiên bản cao hơn); cập nhật cấu hình chọn đích cấu hình và phiên bản của instance đó để phân phối; ngừng hoạt động là đơn gỡ cài đặt (tùy chọn xóa dữ liệu). Cả ba đều tạo đơn qua bộ máy đơn, rồi nhảy tới trung tâm triển khai để xem tiến độ.

</details>

<a id="sec-cluster"></a>
<details>
<summary><b>Triển khai cụm (/cluster-deploy)</b></summary>



- Trình hướng dẫn từng bước để dựng cụm (ba bước, mỗi bước quay lại được, trạng thái được giữ): bước 1 chọn máy chủ (không đánh dấu máy chủ = không thể tiếp tục); bước 2 gán vai trò (cấu thành theo hàng vai trò: vmstorage/vminsert/vmselect/vmauth, đánh dấu vai trò theo máy chủ; vmauth là bắt buộc và được đánh dấu mặc định trên máy chủ đầu tiên; xung đột cổng được gắn cờ tại chỗ); bước 3 đặt tham số và xác nhận đơn (tên nhóm, một phiên bản khóa cho toàn cụm, chế độ triển khai/thực thi, tài khoản/mật khẩu vmauth, xác nhận mở rộng; số shard = số máy chủ lưu trữ, hệ số sao chép suy ra tự động — 2 khi máy chủ lưu trữ ≥2, 1 cho một máy chủ). Không có bước mẫu/hồ sơ: thấy gì đặt nấy; sau khi đặt đơn, đơn theo từng nút thực thi thành một lô.
- vmauth là bắt buộc: nó hạ cánh cùng cụm trong triển khai toàn cụm; nó cũng có thể triển khai độc lập như instance bình thường để vmagent/vmalert chọn làm điểm vào remoteWrite. Sau triển khai toàn cụm, vmauth tự đăng ký thành nguồn dữ liệu, và phán quyết cụm chỉ chuyển xanh sau khi ghi thật và truy vấn thật qua nó đều qua.
- Toàn cụm, một đơn: phân phối nhóm = đơn con theo nút thực thi thành một lô; nếu bất kỳ nút nào trong nhóm thất bại, toàn nhóm không được phân phối. Khôi phục là một thao tác "Khôi phục toàn nhóm" trong danh sách nhóm (thành viên ngừng từng cái, dữ liệu được giữ). Sau triển khai nền tảng tự chạy một phán quyết toàn cụm (hàng nhóm đánh dấu "auto"); cũng có thể chạy lại thủ công.
- Phán quyết cụm = quorum trực tuyến + bao phủ shard đầy đủ + hệ số sao chép đạt; nếu trạng thái bất kỳ nút nào chưa rõ, toàn nhóm không được phán là khỏe (chưa rõ không bao giờ xanh). Dừng một nút lưu trữ khiến phán quyết không xanh và nêu tên shard chưa được bao phủ; nó quay lại xanh sau khi phục hồi.
- Mở rộng: dữ liệu cũ không tự cân bằng lại sau khi thêm nút lưu trữ; mở rộng cần cửa sổ thủ công. Trước phân phối có bước "xác nhận chú thích mở rộng"; không xác nhận API chặn với 422.
- Cách ly theo nhóm: mỗi nhóm có cơ sở cách ly (nhóm đầu tiên 0, rồi tăng dần); cổng dịch theo cơ sở (+100/nhóm), tên container/thư mục/unit mang hậu tố nhóm, nên nhiều cụm có thể cùng tồn tại trên một máy chủ; nhóm hiện có giữ cơ sở 0, không đổi.
- Điều kiện tiên quyết: thành phần cụm trong sổ đăng ký (vmstorage/vminsert/vmselect/vmauth) phải đăng ký đầy đủ trong sổ đăng ký thành phần (seed) trước; trang chặn kèm nhắc nhở nếu thiếu bất kỳ thành phần nào.
- Quy tắc tham số: hệ số sao chép (-replicationFactor) đặt ở phía vminsert, ≤ số shard; số shard = số nút vai trò lưu trữ, tính tự động; đồng vị trí = nhiều vai trò trên một máy chủ.
- Quy tắc trường biểu mẫu: phiên bản cụm = cả bốn thành phần khóa một phiên bản, chọn một lần; kênh triển khai = một kênh cho toàn nhóm (docker hoặc systemd); chế độ thực thi execute = phân phối thật, dry_run = kiểm tra trước thật + chỉ đọc (không gì hạ cánh trên máy chủ).
- Nâng cấp cuốn chiếu toàn cụm: "Nâng cấp toàn nhóm…" trên hàng nhóm, chọn phiên bản đích, và toàn cụm cuốn theo từng nút khóa một phiên bản (nút chứa điểm vào vmauth cuốn cuối cùng; trong một nút storage→insert→select→auth). Mỗi nút phải qua thăm dò trước khi tiến; bất kỳ nút nào thất bại sẽ dừng cuốn và hiển thị trạng thái phiên bản hỗn hợp nguyên trạng. Sau khi cuốn dừng hoặc hoàn tất, "Hạ cấp về phiên bản trước nâng cấp" cuốn toàn cụm ngược lại từ ảnh chụp trước cuốn. Một vòng phán quyết tự chạy sau khi nâng cấp hoàn tất.

</details>

<a id="sec-nightingale"></a>
<details>
<summary><b>Triển khai nhóm Nightingale (khóa thành phần: nightingale)</b></summary>


- Nightingale không dùng cài đặt thường: nhóm phải tạo qua endpoint nhóm (đơn cài đặt trần bị chặn kèm nhắc nhở dùng tạo nhóm) — MySQL + Redis + chính Nightingale, ba dịch vụ trong một đơn, sống chết cùng nhau, khôi phục toàn nhóm.
- Tham số nhóm: máy chủ đích, phiên bản, chế độ thực thi (dry_run/execute), mật khẩu quản trị (bắt buộc, ≥8 ký tự, cấm mật khẩu mặc định chính thức — quản trị viên được tạo với mật khẩu này khi khởi chạy lần đầu kèm ngữ nghĩa buộc đổi), mật khẩu MySQL (tùy chọn; nền tảng tạo và lưu thành hồ sơ thông tin xác thực), nguồn dữ liệu VM (chọn rõ ràng từ danh sách nguồn dữ liệu, dùng để đăng ký nguồn dữ liệu chỉ số của Nightingale trong nhóm).
- Bảng tự tạo khi khởi chạy lần đầu; sau triển khai nguồn dữ liệu VM tự đăng ký vào Nightingale (chọn trực tiếp ở đó cho biểu đồ và cảnh báo). Tên nhóm mặc định là host-<số máy chủ>; tạo nhóm khác trên cùng máy chủ sẽ đụng tên — đổi tên nhóm và thử lại.
- Ngừng dùng đi qua khôi phục toàn nhóm: ba dịch vụ ngừng từng cái và được kiểm chứng đã dừng và trống trước khi dấu "đã khôi phục" hạ cánh.

</details>

<a id="sec-hosts"></a>
<details>
<summary><b>Máy chủ và chi tiết máy chủ (/hosts)</b></summary>


- Đưa máy chủ vào hệ thống, cài đặt Docker và trạng thái nằm ở đây; danh sách lệnh cài Docker đi vào nhật ký tác vụ và kiểm toán.
- Trạng thái instance kết xuất như tổng hợp từ bốn nguồn, nguyên trạng; kiểm toán có thể lọc theo loại đối tượng host.
- Trang máy chủ chỉ lưu tham chiếu thông tin xác thực; hồ sơ thông tin xác thực được quản lý trên trang "Thông tin xác thực".
- Cài đặt Docker là tác vụ kéo dài nhiều phút: sau khi số tác vụ trả về, xem tiến độ và đuôi nhật ký trong trung tâm tác vụ; đào sâu vào bước và biên nhận qua trung tâm tác vụ theo số đơn triển khai.

</details>

<a id="sec-devices"></a>
<details>
<summary><b>Thiết bị (/devices)</b></summary>


- Nhập CSV: hàng lỗi hiển thị từng hàng, không bao giờ thất bại toàn lô âm thầm.
- Khoảng thu thập cấp thiết bị là mặc định; khoảng thực tế rơi vào tầng lưu lượng/trạng thái/sức khỏe/hàng xóm ở lớp tập lựa chọn và module.
- Ranh giới: thao tác thiết bị hàng loạt POST /api/devices/batch không có panel trên trang này.
- Trình bày hiện tại là danh sách thiết bị tối thiểu; phân trang/lọc/xuất CSV không có trên trang này.
- Bật SNMP một chạm qua SSH (thao tác hàng "Bật qua SSH"): trước tiên tạo thông tin xác thực SSH trên trang thông tin xác thực (khóa riêng device_config_ssh / ssh_password), chọn thông tin xác thực trong ngăn kéo và gắn thiết bị → "Nhận diện hãng và trạng thái SNMP" (thăm dò chỉ đọc tự nhận diện hãng; dấu vân tay máy chủ đăng ký khi gặp lần đầu, so sánh nghiêm ngặt về sau) → điền community v2c hoặc người dùng/xác thực/mã hóa v3 cộng tên/vị trí/liên hệ hệ thống → "Xem trước toàn bộ lệnh" và kiểm tra từng lệnh (đổi tham số cần xem trước lại) → "Bật một chạm" (mã xác nhận rủi ro cao) → echo từng lệnh, dừng khi lỗi không thử lại, cuối cùng GET sysDescr SNMP thật với tham số mới — chỉ qua mới tính là đã bật. Mười hãng: Linux chung (net-snmp, tự cài gói nếu thiếu, đã kiểm chứng trên phần cứng thật), Huawei/Cisco/H3C/Juniper/Arista/Fortinet/MikroTik/Dell/HPE (lệnh kiểm chứng từng dòng theo tài liệu tham chiếu lệnh chính thức của nhà cung cấp; hãng chưa kiểm chứng phần cứng thật được đánh dấu "chờ hiệu chuẩn sản xuất" trong UI — kiểm tra toàn bộ lệnh trên thiết bị thử trước khi dùng sản xuất). Kiểm toán chỉ ghi ID thông tin xác thực và hash lệnh, không bao giờ ghi mật khẩu.

</details>

<a id="sec-components"></a>
<details>
<summary><b>Đăng ký thành phần và phiên bản (bước 2 của trình hướng dẫn triển khai "Đăng ký phiên bản")</b></summary>


- Thư viện thành phần đã rời điều hướng cấp cao nhất: đăng ký thành phần/phiên bản/artifact và quản lý phiên bản nằm trong ngăn kéo "Đăng ký phiên bản" cạnh bước 2 "Chọn phiên bản" trong trình hướng dẫn triển khai; địa chỉ /components cũ chuyển hướng tới trình hướng dẫn và mở ngăn kéo đó. Chế độ xem đăng ký chỉ trình bày đăng ký và phiên bản; nó không triển khai trực tiếp.
- Chính sách kênh Alertmanager: hiện chỉ email / Webhook (giới hạn giai đoạn 1, kênh khác chưa tích hợp); tiêu đề ngăn kéo thành phần chỉ nêu mục đích của nó, chính sách kế hoạch chỉ ghi ở đây.
- Quản lý phiên bản theo VS-1: đổi phiên bản mặc định = đúng một lần lật + kiểm toán. Bao phủ kênh Docker và digest image chính thức nằm trong sổ nội bộ.

</details>

<a id="sec-prometheus"></a>
<details>
<summary><b>Prometheus (khóa thành phần: prometheus)</b></summary>


- Thành phần mở rộng của nền tảng, khác với cấu hình scrape của vmagent: tệp cấu hình riêng của nó là prometheus-server.yml (cấu hình scrape của vmagent là prometheus.yml — không đụng tên); phiên bản mặc định v3.16.0, triển khai được qua cả docker và systemd.
- Cách dùng: trong trình hướng dẫn triển khai, đánh dấu prometheus như mọi thành phần → chọn phiên bản → chọn máy chủ → chọn kênh → chỉnh cấu hình của nó ở bước 5 (global/scrape_configs/remote_write/rule_files và các mục cấp cao nhất khác) → lưu bản nháp và kiểm tra hợp lệ (nó có kiểm tra cấu hình riêng: trường cấp cao nhất sai hoặc hình dạng mục sai được nêu tên kèm số dòng) → tạo đơn và phân phối.
- Endpoint sức khỏe /-/healthy (9090); sau triển khai nó tự đăng ký thành nguồn dữ liệu (loại Prometheus) và có thể được liên kết grafana chọn làm nguồn dữ liệu chỉ số; vmagent có thể ghi từ xa vào nó, sau đó thăm dò trên trang nguồn dữ liệu nên hiển thị up.
- Lưu ý: thay đổi cấu hình đi qua đơn cập nhật cấu hình (tự sao lưu trước khi đặt đơn; sao lưu thất bại từ chối đơn); tệp quy tắc được rule_files tham chiếu phải tồn tại tại đường dẫn đã hạ cánh trên máy chủ đích — việc đó thuộc về bạn.

</details>

<a id="sec-categraf"></a>
<details>
<summary><b>Categraf (khóa thành phần: categraf)</b></summary>


- Thành phần chính thức: chọn được trong trình hướng dẫn triển khai, kênh docker / systemd trên cùng chuỗi với các thành phần khác; khoảng thu thập mặc định 60 giây.
- Bước cấu hình của trình hướng dẫn ghi cấu hình chính config.toml (mẫu nền tảng): [global] lấy hostname đã chọn, providers=["local"]; [[writers]] mặc định máy chủ đầu tiên :8428 — đổi thành đích ghi thật; mục [http] bật lắng nghe trên :20090, endpoint sức khỏe /metrics (quy tắc sức khỏe ghi là chờ kiểm chứng cho tới khi thăm dò trực tiếp điền vào; nền tảng không giả vờ đã kiểm chứng).
- Mục ibex và heartbeat của Nightingale cần địa chỉ máy chủ n9e, nền tảng không hardcode: cả hai mục tắt và địa chỉ trống trong mẫu; điền khi cần.
- Cấu hình plugin SNMP vẫn được tạo theo thiết bị trên trang "Tạo cấu hình" (conf/input.snmp/snmp.toml), một tuyến riêng với việc triển khai chính thành phần: dưới systemd cấu hình plugin hạ cánh cùng thư mục với cấu hình chính và tải qua provider cục bộ; dưới docker hôm nay chỉ tệp cấu hình chính được gắn, và cấu hình plugin phải đặt riêng vào /etc/categraf/input.snmp/ của container (khoảng trống đã biết).
- Hàng phiên bản (v0.5.24/v0.5.23/v0.5.22/v0.5.19) đều chờ kiểm chứng khi đăng ký; đơn chỉ mở sau khi digestfill bổ sung digest image/asset.

</details>

<a id="sec-grafana-pack"></a>
<details>
<summary><b>Gói panel thành phần nền tảng Grafana (tự động phân phối khi triển khai grafana)</b></summary>


- Khi grafana triển khai kèm nguồn dữ liệu chỉ số đã liên kết, nền tảng tạo gói panel "Thành phần nền tảng" cùng với provisioning nguồn dữ liệu, hạ cánh trong thư mục Grafana "Thành phần nền tảng" (phân phối qua file provider). Panel thiết bị dùng kênh panel thiết bị của trang MIB; hai kênh không bao giờ trộn lẫn.
- Panel nào được bao gồm phụ thuộc hai điều: hình dạng backend phía sau nguồn dữ liệu chỉ số (VictoriaMetrics một nút / cụm VM / Prometheus) cộng các thành phần đang chạy trên cùng máy chủ hoặc trong cùng đơn với grafana (vmagent/vmalert/prometheus) — thiếu thành phần nghĩa là thiếu panel.
- Panel tham chiếu nguồn dữ liệu qua biến dashboard DS_METRICS, không bao giờ hardcode uid hay địa chỉ; uid mang tiền tố cố định mibui-plat-, và triển khai lại ghi đè cùng uid. Tệp cũ trong thư mục panel được xóa trước phân phối, nên thay đổi cấu thành (thành phần ngừng hoạt động, hình dạng backend thay đổi) không để lại panel cũ.
- Grafana không có nguồn dữ liệu chỉ số đã liên kết: toàn bộ gói bị bỏ qua, lý do ghi trong chi tiết đơn triển khai, và đơn không bị chặn. Để panel vẽ đường cong, /metrics riêng của các thành phần này phải đã được scrape vào nguồn dữ liệu đã chọn.

</details>

<a id="sec-credentials"></a>
<details>
<summary><b>Thông tin xác thực (/credentials)</b></summary>


- Hồ sơ có tên; văn bản thuần đi vào, mã hóa khi lưu, che khi ra; đổi hồ sơ một lần và mọi tham chiếu đi theo.
- Xoay vòng (hàng hồ sơ "Xoay vòng"): xoay vòng ba bước có trạng thái — trước tiên kiểm tra kết nối bằng mật khẩu mới tới thiết bị/instance tham chiếu hồ sơ; chỉ chuyển tham chiếu sau khi kiểm tra qua, giữ mật khẩu cũ 24h để khôi phục một chạm; nếu kiểm tra thất bại, không gì chuyển và đối tượng thất bại được nêu tên. Toàn bộ xoay vòng được kiểm toán. Chỉnh sửa thường (không xoay vòng) có hiệu lực ngay không kiểm tra — dùng xoay vòng cho thông tin xác thực quan trọng.
- Thông tin xác thực SNMP là chỉ đọc trên toàn nền tảng; mật khẩu v3 là payload khe bí mật (#auth/#priv chỉ ghi khe khóa).
- Community ghi / quyền ghi không thể lập hồ sơ; chuỗi community là vật liệu chỉ đọc và không bao giờ echo sau khi lập hồ sơ.
- Khi chỉnh hồ sơ, để trống secret/mật khẩu giữ giá trị hiện tại; khóa riêng SSH lấy toàn văn PEM OpenSSH; mật khẩu SSH là giải pháp tạm — ưu tiên khóa riêng; thông tin xác thực api_token không hỗ trợ xoay vòng có trạng thái, hãy chỉnh hồ sơ trực tiếp.
- Kiểm tra thông tin xác thực = một GET sysUpTime.0 duy nhất tới mỗi thiết bị tham chiếu hồ sơ; thay đổi phân loại được kiểm toán.

</details>

<a id="sec-mib"></a>
<details>
<summary><b>Thư viện MIB và cây OID (/mib-library, /mib-oid)</b></summary>


- Gói MIB phải qua ba kiểm tra hợp lệ — cú pháp, tính đầy đủ IMPORTS, định nghĩa đối tượng; gói thất bại không bao giờ vào cây OID. Cây OID chỉ chiếu gói đã kiểm chứng và seed đặt trước; nguồn gốc lựa chọn là vendor_mib | rfc | measured.
- Nhập thư viện MIB: tệp rời qua POST /api/mib-packages, gói zip qua POST /api/mib-packages/import; hãng kiểm chứng theo khoảng số doanh nghiệp (Huawei 2011 / H3C 25506 / Cisco 9).
- Danh sách đen bảo vệ chống bảng khổng lồ / walk toàn cây (gốc cây con tại và dưới mib-2 luôn bị chặn); kiểm tra trực tiếp một điểm dùng thông tin xác thực hồ sơ thiết bị (không điền tay), và phân loại thất bại cho OID sai/trúng danh sách đen được ghi nguyên trạng.
- Tải gói MIB lên = tải lại phiên bản mới khi nâng cấp; phiên bản cũ được giữ. Cây OID được dựng từ kết quả biên dịch, phân biệt vô hướng/bảng với INDEX hiển thị từng đoạn; hậu tố instance vô hướng .0 luôn hiện diện.
- Khi thư viện MIB trống, nhập tệp ở trên (.mib/.my/.txt hoặc .zip), hoặc đăng ký thư mục qua "Quét nguồn" — quét xem trước trước và chỉ nạp sau khi xác nhận; nhấp thẻ gói phiên bản để xem chi tiết cấp tệp và khoảng trống.

</details>

<a id="sec-templates"></a>
<details>
<summary><b>Tài sản mẫu (đã ngừng dùng)</b></summary>

- Trang chỉ đăng ký, không bao giờ kết xuất, với không tham chiếu tới hệ thống mẫu tạo cấu hình/trình hướng dẫn; mục thanh bên và trang đã bị loại bỏ. Bảng sổ đăng ký và API backend giữ nguyên trạng (0 hàng); khôi phục nó cần dự án mới.

</details>

<a id="sec-quality"></a>
<details>
<summary><b>Chất lượng thu thập (/quality)</b></summary>


- Nối với GET /api/quality/silent-devices và POST /api/health/synthesis/run; im lặng được phán là tổng hợp bốn nguồn "nguồn 4 độ tươi dữ liệu" = down.
- Quy tắc: tiêu thụ vòng tổng hợp bốn nguồn mới nhất, không phán riêng; danh sách trống ≠ không im lặng — khi không có hồ sơ tổng hợp, available=false và một vòng tổng hợp sức khỏe phải chạy trước.
- Instance thành phần im lặng = đã triển khai với mặt dữ liệu nguồn 3 down (up=0 liên tục vượt chu kỳ ngưỡng); gợi ý thiếu chuỗi tái dùng bộ chọn đã có bằng chứng trong tổng hợp (Detail.selector + samples=0), không phán truy vấn lần hai.
- Ranh giới: trường hợp đặc biệt sụt số mẫu >30%, trường hợp đặc biệt sysUpTime quay lui kèm phân loại thất bại có cấu trúc, và lập lịch định kỳ nền chưa được nối.

</details>

<a id="sec-logs"></a>
<details>
<summary><b>Nhật ký (/logs)</b></summary>


- Nối với L1 POST /api/logs/search (platform / deploy / task, cửa sổ thời gian ≤90 ngày, cấp độ, AND nhiều thuật ngữ, page_size ≤500, con trỏ keyset); rào quét platform≤20000 / deploy≤2000 / task≤20000.
- Ranh giới (WP-08): phân mảnh syslog thiết bị theo tháng và FTS5 chưa được nối; bộ lọc device_id / group_id / severity_max / facility / program hiện chưa hỗ trợ.

</details>

<a id="sec-events"></a>
<details>
<summary><b>Trung tâm sự kiện (/events)</b></summary>


- Lọc và phân trang chỉ đọc; API đánh dấu đã đọc nằm ngoài hợp đồng hiện tại. Trường lọc khớp tham số API: kind (loại sự kiện, ví dụ deploy_failed), severity (info/warn/error), read, from/to (cửa sổ thời gian).
- Phía đọc chỉ đọc platform_events (sự kiện nền tảng triển khai/sao lưu/sức khỏe và khác), tách nghiêm ngặt khỏi báo cáo bổ sung của Agent (agent_events), luồng tác vụ (task_events) và SNMP Trap. Nối nhà sản xuất: bộ máy triển khai (một hàng cho mỗi thất bại đơn thật), sao lưu (một hàng mỗi thành công/thất bại), tổng hợp sức khỏe (một hàng cho mỗi vòng hoàn tất).

</details>

<a id="sec-audit"></a>
<details>
<summary><b>Kiểm toán (/audit)</b></summary>


- Nhật ký kiểm toán chỉ thêm: API truy vấn không có điểm vào cập nhật/xóa, và trang này không có điểm vào chỉnh sửa.
- Phạm vi ghi: tạo đơn và chuyển trạng thái, phân phối và tiếp nhận cấu hình, lập hồ sơ/xoay vòng/kiểm tra thông tin xác thực, ngừng instance và khôi phục toàn nhóm, xác nhận thao tác rủi ro cao, kích hoạt sao lưu và khôi phục, đăng nhập và thay đổi tài khoản — mọi thao tác ghi đều kiểm toán đầy đủ (ai, khi nào, trên đối tượng nào, làm gì, kết quả).
- Cách dùng: lọc theo loại đối tượng (ví dụ host / deploy_order / credential) và hành động, phân trang ngược thời gian; xuất kết quả lọc hiện tại để lưu giữ hoặc bàn giao kiểm toán. Kiểm toán là bề mặt bằng chứng chỉ đọc: không thao tác nghiệp vụ nào trên trang viết lại hàng kiểm toán hiện có.

</details>

<a id="sec-tasks"></a>
<details>
<summary><b>Trung tâm tác vụ và chi tiết tác vụ (/tasks)</b></summary>


- Tác vụ được bộ máy thực thi đưa vào hàng đợi; khi executor khởi động lại, đối chiếu khởi động phán tác vụ còn sót tới trạng thái cuối; nguồn sự kiện task_events (seq đơn điệu), kết nối lại bổ sung theo last_seq.

</details>

<a id="sec-setup"></a>
<details>
<summary><b>Khởi chạy lần đầu (/setup)</b></summary>


- Hai bước: đặt khóa chính nền tảng → tạo tài khoản quản trị. Tính năng khác không dùng được cho tới khi cả hai hoàn tất; sau đó điểm vào trình hướng dẫn này đóng vĩnh viễn và bạn hạ cánh ở trang tổng quan.
- Văn bản thuần khóa chính chỉ hiển thị một lần: xuất và lưu ngay, lưu tách khỏi bản sao lưu; mất nó khiến thông tin xác thực không khôi phục được.

</details>

<a id="sec-settings"></a>
<details>
<summary><b>Cài đặt (/settings)</b></summary>


- Thao tác ghi đã nối: tạo sao lưu POST /api/backups, kích hoạt khôi phục POST /api/backups/:id/restore (dừng-và-hoán đổi tệp), tạo/sửa/vô hiệu hóa tài khoản POST/PUT/DELETE /api/users.
- Mã xác nhận thao tác rủi ro cao (thẻ "Mã xác nhận thao tác rủi ro cao" trên trang cài đặt): trong chế độ không đăng nhập, thao tác rủi ro cao như ngừng dùng, khôi phục toàn nhóm, khôi phục cấu hình và khôi phục sao lưu yêu cầu mã xác nhận thứ cấp (chống gọi nhầm bằng script). Mã được người triển khai cấu hình phía máy chủ (MIBUI_DANGER_CONFIRM_CODE); nhập nó trên trang cài đặt chỉ giữ trong phiên trang này (xóa khi đóng), và nó được đính kèm tự động khi thực thi thao tác rủi ro cao.
- Quy tắc khôi phục sao lưu: khôi phục = dừng-và-hoán đổi tệp. API kiểm chứng sha256, tự thực hiện sao lưu trước khôi phục, tạo script khôi phục và đặt trạng thái chờ khôi phục; hoán đổi tệp và khởi động lại do script thực hiện khi đã dừng. Tệp khóa chính không đóng gói vào sao lưu (giải mã thông tin xác thực sau khôi phục phụ thuộc khóa chính gốc, phải giữ tách khỏi sao lưu).
- Sao lưu theo lịch (thẻ "Sao lưu theo lịch và thư mục sao lưu" trên trang cài đặt): ảnh chụp DB nền tảng theo khoảng, chỉ giữ N bản mới nhất; khi bật "tự sao lưu trước hành động lớn", sao lưu được thực hiện tự động trước đặt đơn triển khai / khôi phục toàn đơn / thực thi gỡ cài đặt; khôi phục một chạm = sau khi kích hoạt, nền tảng tự hoán đổi DB khi khởi động tiếp theo (tự sao lưu trước trước), và kích hoạt có thể thu hồi (DELETE /api/backup-restore/pending). Ba quy tắc sao lưu: sao lưu theo lịch và trước hành động chỉ giữ N bản mới nhất, cũ hơn tự xóa; sao lưu thủ công và trước khôi phục không bao giờ tự xóa. Cài đặt sao lưu tự nó nằm trong DB nền tảng, nên khôi phục sao lưu cũ cũng khôi phục cài đặt thời đó.
- Ranh giới: lưu cài đặt toàn cục SPEC B15 (ngưỡng/đồng thời/lưu giữ/health_policies) và xuất/xoay vòng khóa chính độc lập chưa được nối.

</details>

<a id="sec-backup"></a>
<details>
<summary><b>Sao lưu và khôi phục (trang cài đặt)</b></summary>


- Ba loại sao lưu: **sao lưu theo lịch** (thẻ "Sao lưu theo lịch và thư mục sao lưu" trên trang cài đặt, ảnh chụp DB nền tảng theo khoảng), **sao lưu trước hành động** (thực hiện tự động trước hành động lớn như đặt đơn cài đặt / khôi phục toàn đơn / gỡ cài đặt / cập nhật cấu hình; sao lưu thất bại từ chối đơn, xem Trung tâm triển khai), **sao lưu thủ công** ("Tạo sao lưu" trong danh sách sao lưu). Cộng **sao lưu trước khôi phục**: thực hiện tự động khi kích hoạt khôi phục thực thi.
- Lưu giữ: sao lưu theo lịch và trước hành động mỗi loại chỉ giữ N bản mới nhất (đổi được trong thẻ cài đặt; giá trị nền tảng hiện tại 1), cũ hơn tự xóa; sao lưu thủ công và trước khôi phục không bao giờ tự xóa — xóa thủ công trong danh sách sao lưu.
- Khôi phục = kích hoạt hoán đổi DB: nhấp "Khôi phục" trên hàng sao lưu sẽ kích hoạt nó — API kiểm chứng sha256 sao lưu, tự thực hiện sao lưu trước khôi phục, tạo script khôi phục và đặt trạng thái "chờ khôi phục"; hoán đổi tệp thực tế diễn ra khi nền tảng khởi động tiếp theo trong lúc dừng (dừng-và-hoán đổi), sau đó nền tảng ở trạng thái thời điểm sao lưu. Kích hoạt có thể thu hồi (DELETE /api/backup-restore/pending); sau thu hồi lần khởi động tiếp theo vào DB hiện có như thường. Toàn bộ khôi phục được kiểm toán và ghi thành sự kiện nền tảng.
- Khóa chính không đóng gói vào sao lưu: sao lưu chỉ chứa DB nền tảng; giải mã thông tin xác thực sau khôi phục phụ thuộc tệp khóa chính gốc, phải giữ tách khỏi sao lưu (xem "Khởi chạy lần đầu"). Cài đặt sao lưu nằm trong DB nền tảng, nên khôi phục sao lưu cũ cũng khôi phục cài đặt sao lưu thời đó.

</details>

<a id="sec-version-tool"></a>
<details>
<summary><b>Công cụ bổ sung digest phiên bản (lệnh vận hành)</b></summary>


- Hàng digest_pending trong phiên bản thành phần có thể bổ sung ngoại tuyến bằng công cụ: backend/cmd/digestfill tính sha256 từ nguồn chính thức và đăng ký nó (chỉ digest công cụ tính thật mới được ghi; nếu không tính được, hàng giữ chờ — không bao giờ bịa).

</details>

<a id="sec-datasources"></a>
<details>
<summary><b>Nguồn dữ liệu (trang "Nguồn dữ liệu" trong nhóm Vận hành)</b></summary>


- Nguồn dữ liệu là thực thể hạng nhất: tên, loại (VictoriaMetrics/Prometheus/VictoriaLogs/Loki), địa chỉ truy vấn, địa chỉ ghi, xác thực, ghi chú. Hai nguồn gốc:
  - **Đăng ký bên ngoài**: "Thêm nguồn dữ liệu" trên trang nguồn dữ liệu đăng ký nguồn dữ liệu bên ngoài hiện có; với loại chỉ số, địa chỉ ghi trống suy ra từ địa chỉ truy vấn + /api/v1/write. Nó được thăm dò một lần ngay sau đăng ký.
  - **Nền tảng triển khai**: vmauth, VictoriaMetrics một nút, vmselect, vminsert, Prometheus, VictoriaLogs và Loki do nền tảng triển khai tự đăng ký sau triển khai (nguồn gốc đánh dấu "nền tảng triển khai"), địa chỉ theo endpoint instance; hàng như vậy chỉ sửa được ghi chú và không xóa được ở đây (tự loại bỏ cùng gỡ cài đặt instance).
- Trạng thái chỉ suy ra từ thăm dò: khả dụng (truy vấn thời gian thực/endpoint sức khỏe thăm dò thông), chưa xác nhận (chưa thăm dò, hoặc endpoint yêu cầu xác thực — thăm dò không mang thông tin xác thực, trạng thái giữ xám), không tới được (thăm dò thất bại, ghi lý do). Nền tảng đồng bộ + thăm dò mỗi 2 phút; trang cung cấp "Đồng bộ và thăm dò" thủ công hoặc "Thăm dò" theo hàng.
- Cách dùng: đích ghi của vmagent, nguồn dữ liệu của vmalert, và nguồn dữ liệu chỉ số/nhật ký của grafana đều chọn từ cùng một danh sách này ("liên kết nguồn dữ liệu" trong bước cấu hình trình hướng dẫn triển khai). Nếu bộ chọn không có nguồn dữ liệu phù hợp, nhấp "Thêm nguồn dữ liệu" để đăng ký nguồn bên ngoài hiện có tại chỗ; nó tự chọn và lưu liên kết, không cần rời trình hướng dẫn.
- vmagent không còn bị ép hoàn thiện victoria-metrics: triển khai vmagent chỉ cài chính nó; đích ghi được chọn từ nguồn dữ liệu trong bước cấu hình, hoặc mặc định mẫu (loopback một máy chủ) áp dụng, và liên kết có thể thêm sau trong quản lý cấu hình rồi triển khai lại.
- Ranh giới: nguồn dữ liệu bị liên kết thành phần chiếm không xóa được (hủy liên kết trước); remoteWrite/remoteRead của vmalert không theo liên kết nguồn dữ liệu (trong hình dạng cụm, ghi ngược trạng thái dùng mặt ghi, đối tác khác mặt truy vấn); liên kết nguồn dữ liệu grafana có hiệu lực qua tệp provisioning ghi lúc triển khai grafana — sau khi đổi liên kết, triển khai lại grafana.

</details>

<a id="sec-panel-builder"></a>
<details>
<summary><b>Trình tạo panel (trang "Trình tạo panel" trong nhóm Vận hành)</b></summary>



- Cách dùng: đặt tên bản dựng → chọn nguồn dữ liệu chỉ số đã đăng ký → chọn dữ liệu → "Tạo panel" → "Xem trước" để xem biểu đồ → "Lưu bản dựng" → dưới "Phân phối tới Grafana", chọn instance grafana đích và thông tin xác thực, đọc và chọn nguồn dữ liệu của nó → "Phân phối". Bản dựng có thể chỉnh sửa lại và phân phối lại, ghi đè cùng dashboard theo cùng uid không trùng lặp.
- Hai cách chọn dữ liệu: ① chỉ số thành phần — danh sách chỉ số được truy vấn trực tiếp từ nguồn dữ liệu đã chọn nhóm theo job (tên job scrape của nền tảng là tên thành phần); chỉ cần đánh dấu tên chỉ số. ② chỉ số thiết bị SNMP — chọn thiết bị, rồi đánh dấu OID từ bảng ánh xạ panel MIB (cùng bảng và cách dựng với trình tạo panel thiết bị panelgen).
- PromQL do nền tảng lắp: chỉ số thường dạng `metric{job="component"}`; bộ đếm (`*_total`/`*_count`) tự bọc trong `rate(...[4m])` (cửa sổ suy ra từ khoảng scrape 60 giây); panel SNMP lắp theo hình dạng bảng ánh xạ (lớp tốc độ rate×8, lớp trạng thái giá trị thô với tên enum đã dịch). Mỗi panel trong danh sách hiển thị PromQL cuối cùng của nó.
- Xem trước: nền tảng chạy query_range trực tiếp tới nguồn dữ liệu; panel không dữ liệu hoặc nguồn dữ liệu không thăm dò được nêu lý do theo panel — không biểu đồ trống. Trước phân phối, nền tảng chạy lại một truy vấn tức thời cho mỗi panel; bất kỳ panel nào không dữ liệu chặn toàn bộ đơn theo tên — biểu đồ trống không bao giờ xuất xưởng.
- Ranh giới: kiểm tra dữ liệu xem trước và trước phân phối không mang thông tin xác thực nguồn dữ liệu (cùng quy tắc với thăm dò) — nếu endpoint nguồn dữ liệu yêu cầu xác thực, lỗi báo nguyên trạng; phân phối đi qua API Grafana đích với thông tin xác thực chọn từ kho thông tin xác thực (khóa API hoặc "user:password"). Panel SNMP yêu cầu dữ liệu thiết bị đã có trong nguồn dữ liệu đã chọn (vmagent scrape snmp-exporter và ghi vào); ngược lại xem trước hiển thị không dữ liệu và phân phối bị chặn — hành vi kỳ vọng, không phải lỗi. Gói panel thiết bị (phân phối panel thiết bị trên trang MIB) là kênh hiện có riêng cùng tồn tại với trình tạo.
- Quy tắc tiêu đề: tiêu đề panel Grafana chỉ mang tên ngữ nghĩa (tên ý nghĩa nghiệp vụ của chỉ số), không bao giờ tên thiết bị/đối tượng — tên đối tượng vào chú giải và mô tả panel; ngoại lệ duy nhất là panel một đối tượng, tiêu đề "tên ngữ nghĩa · tên đối tượng" (tên ngữ nghĩa trước). Tiêu đề và mô tả dashboard mang danh sách đối tượng đã chọn. Xem trước trong nền tảng hai dòng (tên đối tượng xám nhỏ + tên ngữ nghĩa sáng), không xung đột với quy tắc phía Grafana.
- Trình bày nhiều thiết bị: cùng chỉ số trên nhiều thiết bị gộp thành một biểu đồ (chú giải phân biệt thiết bị), không bao giờ một biểu đồ cho mỗi thiết bị; với nhiều thiết bị biểu đồ chỉ vẽ đường TopN, phần còn lại liệt kê trong mô tả panel, và đào sâu một thiết bị dùng kênh panel thiết bị.

</details>

<a id="sec-states"></a>
<details>
<summary><b>Bốn màu trạng thái</b></summary>


- OK (xanh lá) / cảnh báo (vàng) / bất thường (đỏ) / chưa rõ (xám); chú giải không trải trên bất kỳ trang nào — di chuột lên bất kỳ huy hiệu trạng thái nào để xem tham chiếu bốn màu. Chưa rõ luôn xám; nền tảng không bao giờ tô chưa rõ thành xanh.

</details>

</details>
