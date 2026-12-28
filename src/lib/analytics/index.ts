import debugLib from 'debug';

import { cliProperties } from './properties';
import env from '../env';

import type Tracks from './clients/tracks';
import type { Response } from 'undici';

const debug = debugLib( '@automattic/vip:analytics' );

const clientInfo = {
	...cliProperties,
	os_name: env.os.name,
	os_version: env.os.version,
	os_arch: env.os.arch,
	node_version: env.node.version,
};

export default class Analytics {
	constructor( private readonly client: Tracks ) {}

	public async trackEvent(
		name: string,
		props: Record< string, unknown > = {}
	): Promise< Response | false > {
		if ( process.env.DO_NOT_TRACK ) {
			debug( `trackEvent() for ${ name } => skipping per DO_NOT_TRACK variable` );
			return false;
		}

		return this.client.trackEvent( name, {
			...props,
			...clientInfo,
		} );
	}
}
