import {DatabricksDataSourceOptions} from '../../types';

type AuthOptions = Pick<DatabricksDataSourceOptions, 'authenticationMethod' | 'oauthPassThru'>;

const PASS_THROUGH = 'oauth2_pass_through';
const LEGACY_PASS_THROUGH = 'azure_entra_pass_thru';

/**
 * Grafana only forwards the signed-in user's OAuth token when `oauthPassThru` is set, so keep it in sync with the
 * authentication method, and migrate the legacy Azure Entra pass-through method name.
 * Setup for forwarding the identity: https://grafana.com/developers/plugin-tools/how-to-guides/data-source-plugins/add-authentication-for-data-source-plugins#forward-oauth-identity-for-the-logged-in-user
 */
export function normalizeAuthOptions<T extends AuthOptions>(jsonData: T): T {
    const authenticationMethod =
        jsonData.authenticationMethod === LEGACY_PASS_THROUGH ? PASS_THROUGH : jsonData.authenticationMethod;
    const oauthPassThru = authenticationMethod === PASS_THROUGH;

    if (authenticationMethod === jsonData.authenticationMethod && oauthPassThru === jsonData.oauthPassThru) {
        return jsonData;
    }
    return {...jsonData, authenticationMethod, oauthPassThru};
}
