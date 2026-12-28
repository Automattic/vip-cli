import debugLib from 'debug';
import { InvalidTokenError } from 'jwt-decode';

import http from '../lib/api/http';
import tokenCache from '../lib/rechallenge/token-cache';
import Token, { ENV_TOKEN_NAME, KeychainError } from '../lib/token';
import { trackEvent } from '../lib/tracker';

const debug = debugLib( '@automattic/vip:logout' );

export default async (): Promise< void > => {
	if ( Token.isEnvironmentSet() ) {
		console.log(
			`The ${ ENV_TOKEN_NAME } environment variable is still active. Unset it to stop authenticating with that token; stored credentials were left untouched.`
		);
		return;
	}

	let storedToken: Token | undefined;
	try {
		storedToken = await Token.get();
	} catch ( err ) {
		// A token that cannot be read cannot be revoked. Deleting it anyway would
		// leave it valid on the server with no local copy.
		if ( err instanceof KeychainError ) {
			throw new KeychainError( 'revoke', err.cause );
		}
		if ( ! ( err instanceof InvalidTokenError ) ) {
			throw err;
		}
		debug( 'Skipping server-side logout; the stored value is not a token' );
	}

	try {
		if ( storedToken?.raw ) {
			// Send the token read above. A second read could be refused, and the
			// token would be deleted below without having been revoked.
			await http( '/logout', {
				method: 'post',
				headers: { Authorization: `Bearer ${ storedToken.raw }` },
			} );
		}
	} finally {
		await Token.purge();

		try {
			await tokenCache.clearAll();
		} catch ( err ) {
			debug( 'Could not clear cached elevated tokens:', err );
		}
	}

	await trackEvent( 'logout_command_execute' );
};
