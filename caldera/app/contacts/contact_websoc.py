import json
from aiohttp import web


from app.utility.base_world import BaseWorld


class Contact(BaseWorld):

    def __init__(self, services):
        self.name = 'WS'
        self.description = 'Accept beacons through a REST API endpoint'
        self.app_svc = services.get('app_svc')
        self.contact_svc = services.get('contact_svc')
        self.log = self.create_logger('contact_http')

    async def start(self):
        self.app_svc.application.router.add_route('GET', '/ws', self._beacon)

    async def _beacon(self, request):
        ws_scheme = 'wss' if request.secure else 'ws'
        ws = web.WebSocketResponse()
        await ws.prepare(request)
        async for message in ws:
            try:
                profile = json.loads(self.contact_svc.decode_bytes(message.data))
                    
                allowed_fields = {'paw', 'contact', 'platform', 'architecture', 'executors', 'results', 'channel_test'}
                profile = {key: value for key, value in profile.items() if key in allowed_fields}
                profile['paw'] = profile.get('paw')
                profile['contact'] = profile.get('contact', self.name)
                profile['server'] = f'{ws_scheme}://{request.host}'
                agent, instructions = await self.contact_svc.handle_heartbeat(**profile)
                test_task = await self.contact_svc.get_service('channel_test_svc').next_test(agent.paw) if 'channel_test' not in profile and not profile.get('results') else None
                response = dict(paw=agent.paw,
                                sleep=await agent.calculate_sleep(),
                                watchdog=agent.watchdog,
                                instructions=json.dumps([json.dumps(i.display) for i in instructions]))
                if test_task is not None:
                    response['channel_test'] = test_task
                if agent.pending_contact != agent.contact:
                    response['new_contact'] = agent.pending_contact
                    self.log.debug('Sending agent instructions to switch from channel %s to %s' % (agent.contact, agent.pending_contact))
                if agent.executor_change_to_assign:
                    response['executor_change'] = agent.assign_pending_executor_change()
                    self.log.debug('Asking agent to update executor: %s', response.get('executor_change'))
                encoded_data = self.contact_svc.encode_string(json.dumps(response))
                await ws.send_str(encoded_data)
                

            except Exception as e:
                self.log.error('Malformed beacon: %s' % e)
        return ws