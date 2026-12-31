# Creates COUNT organizations with the people in case.go, inside Zulip's own shell.
# zulip.sh puts COUNT in front.
import json
import secrets
import time

from zerver.actions.create_realm import do_create_realm
from zerver.actions.create_user import do_create_user
from zerver.actions.realm_settings import do_set_realm_authentication_methods
from zerver.actions.users import do_change_can_change_user_emails, do_change_can_create_users, do_deactivate_user
from zerver.models import Message, Recipient, Stream, Subscription, UserProfile
from zerver.models.clients import get_client
from zerver.models.groups import NamedUserGroup, SystemGroups
from zerver.tornado.django_api import get_user_events, request_event_queue, send_event_rollback_unsafe

PEOPLE = [
    ("Ada Bello", "ada", UserProfile.ROLE_REALM_OWNER),
    ("Ines Prado", "ines", UserProfile.ROLE_REALM_ADMINISTRATOR),
    ("Mei Tanaka", "mei", UserProfile.ROLE_MEMBER),
    ("Noam Levy", "noam", UserProfile.ROLE_MEMBER),
    ("Gus Okafor", "gus", UserProfile.ROLE_GUEST),
    ("Dora Lind", "dora", UserProfile.ROLE_MEMBER),
]
realms = []
for _ in range(COUNT):  # noqa: F821
    name = "p" + secrets.token_hex(6)
    realm = do_create_realm(string_id=name, name="Whisperwell")
    accounts = {}
    for full_name, short, role in PEOPLE:
        user = do_create_user(
            f"{short}@example.com",
            "correct horse battery",
            realm,
            full_name,
            role=role,
            realm_creation=role == UserProfile.ROLE_REALM_OWNER,
            tos_version=None,
            acting_user=None,
        )
        accounts[full_name.split()[0]] = {"id": user.id, "email": user.delivery_email, "key": user.api_key}
        if short == "dora":
            do_deactivate_user(user, acting_user=None)
        if short == "ines":
            # Only someone at the server can give these.
            do_change_can_create_users(user, True)
            do_change_can_change_user_emails(user, True)
    # Only the channel that Whisperwell starts with too, and without the messages in it.
    Stream.objects.filter(realm=realm).exclude(name="general").delete()
    general = Stream.objects.get(realm=realm)
    in_channels = Subscription.objects.filter(user_profile__realm=realm, recipient__type=Recipient.STREAM)
    in_channels.exclude(recipient=general.recipient).delete()
    Message.objects.filter(realm=realm, recipient=general.recipient).delete()
    general.description = "For everyone"
    general.rendered_description = "<p>For everyone</p>"
    general.first_message_id = None
    general.creator = None
    general.can_administer_channel_group = NamedUserGroup.objects.get(
        realm_for_sharding_id=realm.id, name=SystemGroups.NOBODY
    )
    general.save()
    in_channels.update(color="#76ce90")
    realm.refresh_from_db()
    # Zulip writes about new channels there. M2 brings that.
    realm.new_stream_announcements_stream = None
    realm.zulip_update_announcements_stream = None
    realm.save()
    # Reserve the last organization for the case without passwords.
    if len(realms) == COUNT - 1:  # noqa: F821
        methods = realm.authentication_methods_dict()
        methods["Email"] = False
        if "LDAP" in methods:
            methods["LDAP"] = False
        do_set_realm_authentication_methods(realm, methods, acting_user=None)
    realms.append({"realm": name, "accounts": accounts})


def wait_for_events(user):
    """Waits until Zulip has handed out every event so far.

    Welcome Bot writes to everyone, and the events of that come later, in order. Just
    after a start that takes seconds, and a case would get them in its new queue.
    """
    queue = request_event_queue(user, get_client("internal"), False, False, False, None, event_types=["parity_mark"])
    send_event_rollback_unsafe(user.realm, {"type": "parity_mark"}, [user.id])
    until = time.monotonic() + 60
    while not get_user_events(user, queue.queue_id, -1):
        if time.monotonic() > until:
            raise TimeoutError("Zulip didn't hand out its events in 60 seconds")
        time.sleep(0.05)


if realms:
    wait_for_events(UserProfile.objects.get(id=realms[-1]["accounts"]["Ada"]["id"]))
print(json.dumps(realms))
