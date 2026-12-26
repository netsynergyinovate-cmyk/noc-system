import { expect, test } from "@playwright/test";
import { createMockCustomers } from "../src/lib/dashboard/mock-data";
import { contextFor, signUp, type Cookies } from "./billing-ui";

const customers = createMockCustomers();
const targetCustomer = customers.find((c) => c.id === "customer-042")!;

let cookies: Cookies;

test.beforeAll(async ({ browser }) => {
  const context = await browser.newContext({
    baseURL: "http://localhost:3101",
  });
  cookies = await signUp(context, "Petugas Peta Satelit");
  await context.close();
});

test.describe("Upgrade CustomerMap: Satelit, GPS, ODP, tanpa jalur fiber", () => {
  test("memuat peta dengan layer satelit Google Hybrid secara default beserta atribusinya", async ({
    browser,
  }) => {
    const { context, page, errors } = await contextFor(browser, cookies);
    await page.goto("/app");

    const map = page.getByTestId("customer-map");
    await expect(map).toBeVisible();

    // Tombol layer switcher berada pada mode Satelit secara default
    const switcher = page.getByTestId("layer-switcher");
    await expect(switcher).toBeVisible();
    await expect(switcher).toHaveAttribute("data-layer", "satellite");
    await expect(switcher).toContainText("Satelit");

    // Atribusi peta memuat tautan Google Maps
    const attribution = map.locator(".leaflet-control-attribution");
    await expect(attribution).toBeVisible();
    await expect(attribution).toContainText("Google Maps");
    await expect(attribution.locator('a[href*="google.com/maps"]')).toHaveCount(
      1,
    );

    // Memverifikasi tile satelit google.com (mt0-mt3) dimuat
    const tileImages = map.locator('.leaflet-tile-pane img[src*="google.com"]');
    await expect.poll(async () => await tileImages.count()).toBeGreaterThan(0);

    expect(errors).toEqual([]);
    await context.close();
  });

  test("tombol layer switcher mengalihkan tampilan antara Satelit dan Peta Jalan", async ({
    browser,
  }) => {
    const { context, page, errors } = await contextFor(browser, cookies);
    await page.goto("/app");

    const map = page.getByTestId("customer-map");
    const switcher = page.getByTestId("layer-switcher");
    const attribution = map.locator(".leaflet-control-attribution");

    // Keadaan awal: Satelit
    await expect(switcher).toHaveAttribute("data-layer", "satellite");
    await expect(switcher).toContainText("Satelit");
    await expect(attribution).toContainText("Google Maps");

    // Alihkan ke Peta Jalan (OpenStreetMap)
    await switcher.click();
    await expect(switcher).toHaveAttribute("data-layer", "streets");
    await expect(switcher).toContainText("Peta Jalan");
    await expect(attribution).toContainText("OpenStreetMap");

    // Alihkan kembali ke Satelit
    await switcher.click();
    await expect(switcher).toHaveAttribute("data-layer", "satellite");
    await expect(switcher).toContainText("Satelit");
    await expect(attribution).toContainText("Google Maps");

    expect(errors).toEqual([]);
    await context.close();
  });

  test("tombol GPS 'Lokasi Saya' memiliki label aksesibel dan memicu penandaan posisi teknisi", async ({
    browser,
  }) => {
    const { context, page, errors } = await contextFor(browser, cookies);

    // Beri izin dan koordinat geolokasi tiruan di Bandung
    await context.grantPermissions(["geolocation"]);
    await context.setGeolocation({ latitude: -6.9175, longitude: 107.6191 });

    await page.goto("/app");

    const gpsBtn = page.getByTestId("gps-button");
    await expect(gpsBtn).toBeVisible();
    await expect(gpsBtn).toHaveAttribute("aria-label", "Lokasi Saya");
    await expect(gpsBtn).toContainText("Lokasi Saya");

    // Klik tombol GPS
    await gpsBtn.click();

    // Memverifikasi tombol menandai status lokasi ditemukan
    await expect(gpsBtn).toHaveAttribute("data-located", "true");

    // Memverifikasi marker lokasi pengguna muncul di layer Leaflet
    const hasUserMarker = await page.evaluate(() => {
      const container = document.querySelector(
        '[data-testid="customer-map"] .leaflet-container',
      ) as HTMLElement & { _leaflet_map?: any };
      const leafletMap = container?._leaflet_map;
      if (!leafletMap) return false;
      let found = false;
      leafletMap.eachLayer((layer: any) => {
        if (layer.options?.fillColor === "#2563eb") {
          found = true;
        }
      });
      return found;
    });
    expect(hasUserMarker).toBe(true);

    expect(errors).toEqual([]);
    await context.close();
  });

  test("titik distribusi ODP terpasang pada peta beserta data aksesibelnya", async ({
    browser,
  }) => {
    const { context, page, errors } = await contextFor(browser, cookies);
    await page.goto("/app");

    const map = page.getByTestId("customer-map");
    await expect(map).toBeVisible();

    // Peta memiliki atribut jumlah titik ODP
    const odpCountAttr = await map.getAttribute("data-odp-count");
    expect(Number(odpCountAttr)).toBeGreaterThanOrEqual(8);

    // Daftar marker ODP terdaftar di penampung aksesibel
    const odpMarkers = page.getByTestId("odp-marker");
    await expect(odpMarkers).toHaveCount(Number(odpCountAttr));

    // ODP spesifik seperti ODP-CHP-01 terdaftar
    const chpOdp = page.locator(
      '[data-testid="odp-marker"][data-odp-name="ODP-CHP-01"]',
    );
    await expect(chpOdp).toBeVisible();
    await expect(chpOdp).toContainText("ODP-CHP-01");

    // Ikon perangkat gaya halaman Peta Jaringan: ODP kotak magenta #c026d3,
    // pelanggan ikon rumah. Koreksi pengguna 26 Des 2026: jalur fiber tidak
    // ditampilkan, yang penting tempatnya (data-jalur-count = 0).
    const iconCounts = await page.evaluate(() => {
      const mapEl = document.querySelector('[data-testid="customer-map"]');
      const deviceIcons = [
        ...document.querySelectorAll(
          '[data-testid="customer-map"] .custom-device-icon',
        ),
      ];
      return {
        odpIcons: deviceIcons.filter((el) =>
          el.innerHTML.includes("#c026d3"),
        ).length,
        customerIcons: document.querySelectorAll(
          '[data-testid="customer-map"] .custom-customer-icon',
        ).length,
        jalur: Number(mapEl?.getAttribute("data-jalur-count") ?? 0),
      };
    });
    expect(iconCounts.odpIcons).toBe(Number(odpCountAttr));
    expect(iconCounts.customerIcons).toBeGreaterThan(0);
    expect(iconCounts.jalur).toBe(0);

    expect(errors).toEqual([]);
    await context.close();
  });

  test("menyorot pelanggan via URL menampilkan banner nama+ODP tanpa jalur fiber", async ({
    browser,
  }) => {
    const { context, page, errors } = await contextFor(browser, cookies);
    await page.goto(`/app?focus=${targetCustomer.id}`);

    const map = page.getByTestId("customer-map");
    const banner = page.getByTestId("map-focus-banner");
    await expect(banner).toBeVisible();
    await expect(banner).toContainText(targetCustomer.name);
    await expect(banner).toContainText(targetCustomer.odpName);
    // Tanpa jalur/rute: tidak ada polyline di peta dashboard.
    await expect(map).toHaveAttribute("data-jalur-count", "0");
    const polylineCount = await page.evaluate(() => {
      const container = document.querySelector(
        '[data-testid="customer-map"] .leaflet-container',
      ) as HTMLElement & { _leaflet_map?: any };
      let count = 0;
      container?._leaflet_map?.eachLayer((layer: any) => {
        if (Array.isArray(layer._latlngs) && layer._latlngs.length >= 2) count++;
      });
      return count;
    });
    expect(polylineCount).toBe(0);

    const showAllBtn = page.getByRole("button", { name: "Tampilkan semua" });
    await showAllBtn.click();
    await expect(banner).toHaveCount(0);

    expect(errors).toEqual([]);
    await context.close();
  });
});
