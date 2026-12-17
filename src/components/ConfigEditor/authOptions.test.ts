import {normalizeAuthOptions} from './authOptions';

describe('normalizeAuthOptions', () => {
    it('enables Grafana token forwarding for OAuth pass-through', () => {
        expect(normalizeAuthOptions({authenticationMethod: 'oauth2_pass_through'})).toEqual({
            authenticationMethod: 'oauth2_pass_through',
            oauthPassThru: true,
        });
    });

    it('migrates the legacy Azure Entra pass-through method and enables token forwarding', () => {
        expect(normalizeAuthOptions({authenticationMethod: 'azure_entra_pass_thru', hostname: 'h'})).toEqual({
            authenticationMethod: 'oauth2_pass_through',
            hostname: 'h',
            oauthPassThru: true,
        });
    });

    it('disables token forwarding for every other method', () => {
        for (const authenticationMethod of ['dsn', 'm2m', 'oauth2_client_credentials', undefined]) {
            expect(normalizeAuthOptions({authenticationMethod, oauthPassThru: true}).oauthPassThru).toBe(false);
        }
    });

    it('returns the same object when nothing needs to change', () => {
        const jsonData = {authenticationMethod: 'oauth2_pass_through', oauthPassThru: true};
        expect(normalizeAuthOptions(jsonData)).toBe(jsonData);
    });
});
