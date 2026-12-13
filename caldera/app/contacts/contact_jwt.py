import json
import jwt
import time
from aiohttp import web

from app.utility.base_world import BaseWorld

SECRET_KEY = "SiEdd"

class Contact(BaseWorld):

    def __init__(self, services):
        self.name = 'jwt'
        self.description = 'Accept beacons through a JWT'
        self.app_svc = services.get('app_svc')
        self.contact_svc = services.get('contact_svc')
        self.log = self.create_logger('contact_jwt')

    async def start(self):
        self.app_svc.application.router.add_route('POST', '/beacon/jwt', self._beacon)

    async def _beacon(self, request):
        try:
            
            auth_header = request.headers.get("Authorization", "")
            if not auth_header.startswith("Bearer "):
                raise web.HTTPUnauthorized(text="Bearer token required")

            token = auth_header.removeprefix("Bearer ")
            jwt_header = jwt.decode(token, SECRET_KEY, algorithms=["HS256"])

            profile = jwt_header.get("profile")
            if not isinstance(profile, dict):
                raise web.HTTPBadRequest(text="JWT profile must be an object")

            allowed_fields = {"paw", "contact", "platform", "architecture","executors", "results", "channel_test",}
            profile = {key: value for key, value in profile.items() if key in allowed_fields}
            profile["paw"] = profile.get("paw")
            profile['contact'] = profile.get('contact', self.name)
            profile['server'] = f'{request.scheme}://{request.host}'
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
                self.log.debug('Sending agent instructions to switch from C2 channel %s to %s' % (agent.contact, agent.pending_contact))
            if agent.executor_change_to_assign:
                response['executor_change'] = agent.assign_pending_executor_change()
                self.log.debug('Asking agent to update executor: %s', response.get('executor_change'))
            
            now = int(time.time())
            claims = {
                "profile": response,
                "iat": now,
                "exp": now + 3600,
                }
            token = jwt.encode(claims, SECRET_KEY, algorithm="HS256")
            return web.Response(status=200, headers={"Authorization": f"Bearer {token}"})
        except Exception as e:
            self.log.error('Malformed beacon: %s' % e)
