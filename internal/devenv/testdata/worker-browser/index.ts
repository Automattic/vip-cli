import {
	Request, Response, onClientRequest, onOriginRequest, onOriginResponse, onClientResponse,
} from '@automattic/vip-edge-workers-sdk';

export {
	alloc, on_client_request, on_origin_request, on_origin_response, on_client_response,
} from '@automattic/vip-edge-workers-sdk/assembly/index';

onClientRequest( ( request: Request ): void => {
	request.headers.set( 'x-local-request', 'client' );
	if ( request.path == '/probe/leave' ) {
		request.url = '/?rest_route=/wp/v2/types/post';
	}
} );

onOriginRequest( ( request: Request ): void => {
	if ( request.headers.get( 'x-local-request' ) == 'client' ) {
		request.url = '/?rest_route=/wp/v2/types/post';
	}
} );

onOriginResponse( ( response: Response ): void => {
	response.headers.set( 'x-local-origin', 'ran' );
} );

onClientResponse( ( response: Response ): void => {
	response.headers.set( 'x-local-client', 'ran' );
} );
