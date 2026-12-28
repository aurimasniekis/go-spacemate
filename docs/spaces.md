# Spaces

Nobody sees a space of SpaceMan until an administrator connects it under
Settings, Spaces.

<Shot name="settings-spaces" alt="The connected spaces, and the others SpaceMan has" />

| Setting | What it does |
| ------- | ------------ |
| Task prefix | starts the keys, such as `ORB-42`; fixed after the first task |
| Who takes part | members only, or also whoever is in a connected channel |
| Proposals | whether new tasks are taken |
| Assistant may tell | the most it says to anybody, see [What it may tell](inquiry-role.md) |
| Documents | which files of SpaceMan's role memory it may read, and from which level |
| Instructions | what the assistant should know about this project |
| Notifications | what people hear about |

## Members

| Role in the space | May |
| ----------------- | --- |
| Viewer | read the board and ask |
| Contributor | also propose and comment |
| Manager | also review, if their account is a Reviewer |

Administrators may do everything in every space. More under
[Permissions](permissions.md).

If somebody else removed a person while you had the list open, changing their
role does not add them again: the list refreshes, and you can add them if you
meant to. Through the API, `PUT /spaces/{id}/members/{user_id}` adds or changes;
with the header `If-Match: *` it only changes, and answers 412 for somebody who
is not a member. Any other value of the header changes nothing.

## Disable or remove

A disabled space is closed for everybody but administrators, and its channels
get no answers. Approved tasks are still delivered and followed.

Removing a connection never deletes anything in SpaceMan. A space that has
tasks cannot be removed, so their history stays; disable it.
