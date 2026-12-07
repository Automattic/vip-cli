// Loaded in the Node entrypoint and every dispatched bin. Leave opt-out
// enabled until the Tracks transport points exclusively at our fixture.
const { createRequire } = require( 'node:module' );
const undici = createRequire( process.argv[ 1 ] )( 'undici' );
const fetch = undici.fetch;
const host = process.env.API_HOST;
if ( ! /^http:\/\/127\.0\.0\.1:\d+$/.test( host ) ) {
	throw new Error( 'Expected a loopback API fixture' );
}
undici.fetch = ( url, options ) => {
	if ( String( url ) === 'https://public-api.wordpress.com/rest/v1.1/tracks/record' ) {
		return fetch( host + '/tracks', options );
	}
	if ( ! String( url ).startsWith( host + '/' ) ) {
		throw new Error( 'Unexpected request outside fixture' );
	}
	return fetch( url, options );
};
if ( process.env.VIP_TRACKS_TEST_OPTOUT !== '1' ) {
	delete process.env.DO_NOT_TRACK;
}
