from aiohttp import web

from app.api.v2.handlers.base_api import BaseApi


class ChannelTestApi(BaseApi):
    def __init__(self, services):
        super().__init__(auth_svc=services['auth_svc'])
        self.tests = services['channel_test_svc']
        self.data_svc = services['data_svc']

    def add_routes(self, app):
        app.router.add_post('/channel-tests', self.start_run)
        app.router.add_post('/channel-tests/whoami', self.start_whoami)
        app.router.add_get('/channel-tests', self.list_runs)
        app.router.add_get('/channel-tests/{run_id}', self.get_run)

    async def start_run(self, request):
        try:
            body = await request.json()
        except (ValueError, TypeError):
            raise web.HTTPBadRequest(text='Expected JSON object')
        paw = body.get('paw') if isinstance(body, dict) else None
        if not isinstance(paw, str) or not paw:
            raise web.HTTPBadRequest(text='paw is required')
        test_data = body.get('data')
        if not isinstance(test_data, str) or not test_data or len(test_data.encode('utf-8')) > 256:
            raise web.HTTPBadRequest(text='data must be a non-empty string of at most 256 UTF-8 bytes')
        agents = await self.data_svc.locate('agents', dict(paw=paw))
        if not agents:
            raise web.HTTPNotFound(text='Agent not found')
        run = await self.tests.start_run(paw, test_data)
        return web.json_response({'run_id': run.run_id, 'paw': run.paw}, status=201)

    async def start_whoami(self, request):
        try:
            body = await request.json()
        except (ValueError, TypeError):
            raise web.HTTPBadRequest(text='Expected JSON object')
        paw = body.get('paw') if isinstance(body, dict) else None
        if not isinstance(paw, str) or not paw:
            raise web.HTTPBadRequest(text='paw is required')
        if not await self.data_svc.locate('agents', dict(paw=paw)):
            raise web.HTTPNotFound(text='Agent not found')
        run = await self.tests.start_whoami(paw)
        return web.json_response({'run_id': run.run_id, 'paw': paw}, status=201)

    async def list_runs(self, request):
        return web.json_response(await self.tests.list_runs())

    async def get_run(self, request):
        run = await self.tests.get_run(request.match_info['run_id'])
        if run is None:
            raise web.HTTPNotFound(text='Run not found')
        return web.json_response({
            'run_id': run.run_id,
            'paw': run.paw,
            'tests': [
                {'test_id': test.test_id, 'channel': test.channel,
                 'status': test.status, 'expected': test.expected,
                 'received': test.received, 'rule_id': test.rule_id}
                for test in run.tests if test.channel != 'whoami'
            ],
        })
