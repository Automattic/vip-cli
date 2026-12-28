import Factory from 'lando/lib/factory';
import LandoPromise from 'lando/lib/promise';
import landoBuilder from 'lando/plugins/lando-core/compose/lando/builder';
import utilityBuilder from 'lando/plugins/lando-core/types/utility/builder';
import proxyPlugin from 'lando/plugins/lando-proxy';
import { getFirstOpenPort, ports2Urls } from 'lando/plugins/lando-proxy/lib/utils';
import proxyBuilder from 'lando/plugins/lando-proxy/services/proxy/builder';
import { EventEmitter } from 'node:events';
import { tmpdir } from 'node:os';

function createProxyConfig() {
	const { config } = proxyPlugin( {
		config: { domain: 'vipdev.site' },
		events: new EventEmitter(),
	} );

	return { ...config, userConfRoot: tmpdir(), appEnv: {}, appLabels: {} };
}

function getPublishedPorts( config, http, https ) {
	const factory = new Factory();
	factory.add( landoBuilder );
	factory.add( utilityBuilder );
	const Proxy = factory.add( proxyBuilder );

	const proxy = new Proxy( http, https, config );
	return proxy.data.flatMap( fragment => fragment.services?.proxy?.ports ?? [] );
}

function scannerWithBusyPorts( ...busyUrls ) {
	// Supply deterministic probe results without opening sockets.
	return urls =>
		LandoPromise.resolve( urls.map( url => ( { url, status: busyUrls.includes( url ) } ) ) );
}

describe( 'Lando proxy port bindings', () => {
	it.each( [
		{
			name: 'preferred ports are available',
			busyUrls: [],
			expectedPorts: [ '127.0.0.1:80:80', '127.0.0.1:443:443', '127.0.0.1::8080' ],
		},
		{
			name: 'preferred ports are busy',
			busyUrls: [ 'http://127.0.0.1:80', 'https://127.0.0.1:443' ],
			expectedPorts: [ '127.0.0.1:8000:80', '127.0.0.1:444:443', '127.0.0.1::8080' ],
		},
	] )(
		'publishes HTTP, HTTPS, and the API on loopback when $name',
		async ( { busyUrls, expectedPorts } ) => {
			const config = createProxyConfig();
			const scanner = scannerWithBusyPorts( ...busyUrls );
			const http = await getFirstOpenPort(
				scanner,
				ports2Urls( [ config.proxyHttpPort, ...config.proxyHttpFallbacks ] )
			);
			const https = await getFirstOpenPort(
				scanner,
				ports2Urls( [ config.proxyHttpsPort, ...config.proxyHttpsFallbacks ], true )
			);

			expect( getPublishedPorts( config, http, https ) ).toEqual( expectedPorts );
		}
	);
} );
