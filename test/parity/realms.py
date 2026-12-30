# Creates COUNT organizations with the people in case.go, inside Zulip's own shell.
# zulip.sh puts COUNT in front.
import json
import secrets

from zerver.actions.create_realm import do_create_realm
from zerver.actions.create_user import do_create_user
from zerver.actions.users import do_deactivate_user
from zerver.models import UserProfile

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
    realms.append({"realm": name, "accounts": accounts})
print(json.dumps(realms))
