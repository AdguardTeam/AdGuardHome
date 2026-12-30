import { test, expect, type Page } from '@playwright/test';
import { Resolver } from 'node:dns/promises';

import { login } from '../helpers/login';

const DNS_HOST = '127.0.0.1';
const DNS_PORT = 5353;
const DNS_TIMEOUT = 15_000;

const resolver = new Resolver({ timeout: DNS_TIMEOUT, tries: 1 });
resolver.setServers([`${DNS_HOST}:${DNS_PORT}`]);

const lookupDomain = async (domain: string): Promise<string[]> => {
    const addresses = await resolver.resolve4(domain);
    expect(addresses.length).toBeGreaterThan(0);

    return addresses.sort();
};

type DnsSetting = 'safebrowsing' | 'parental';

const setToggleState = async (page: Page, setting: DnsSetting | 'safesearch', checked: boolean) => {
    const input = page.locator(`input#${setting}`);
    if ((await input.isChecked()) === checked) {
        return;
    }

    const endpoint = setting === 'safesearch' ? 'safesearch/settings' : setting;
    const [response] = await Promise.all([
        page.waitForResponse(
            (res) =>
                res.request().method() === 'PUT' &&
                new URL(res.url()).pathname === `/control/${endpoint}`,
        ),
        page.locator(`label[for="${setting}"]`).click(),
    ]);

    expect(response.ok()).toBeTruthy();
    await expect(input).toBeChecked({ checked });
};

const checkDnsToggle = async (page: Page, setting: DnsSetting, domain: string) => {
    // Allow time for the initial lookup and both DNS transitions.
    test.slow();
    const initialState = await page.locator(`input#${setting}`).isChecked();
    const initialResult = await lookupDomain(domain);

    try {
        await setToggleState(page, setting, !initialState);
        await expect(async () => {
            expect(await lookupDomain(domain)).not.toEqual(initialResult);
        }).toPass({ timeout: DNS_TIMEOUT });
    } finally {
        await setToggleState(page, setting, initialState);
    }

    await expect(async () => {
        expect(await lookupDomain(domain)).toEqual(initialResult);
    }).toPass({ timeout: DNS_TIMEOUT });
};

test.describe('General Settings', () => {
    // These switches update the same running DNS server.
    test.describe.configure({ mode: 'default' });

    // TODO(ik): fragile tests, need to rewrite later
    test.skip(() => !!process.env.CI, 'Skipped on CI: fragile tests');

    test.beforeEach(async ({ page }) => {
        await login(page);
        await page.goto('/#settings');
    });

    test('should toggle browsing security feature and verify DNS changes', async ({ page }) => {
        await checkDnsToggle(page, 'safebrowsing', 'totalvirus.com');
    });

    test('should toggle parental control feature and verify DNS changes', async ({ page }) => {
        await checkDnsToggle(page, 'parental', 'pornhub.com');
    });

    test('should toggle safe search feature', async ({ page }) => {
        const initialState = await page.locator('input#safesearch').isChecked();

        await setToggleState(page, 'safesearch', !initialState);
        await setToggleState(page, 'safesearch', initialState);
    });
});
