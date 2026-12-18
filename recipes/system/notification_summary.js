// SecondPhone recipe: notification_summary
// Counts the notifications the phone is holding, grouped by app and conversation title.
// args: {"package": "optional app package, e.g. com.kakao.talk", "limit": 1-50 (default 50)}
// Result: {status, total, groups: [{package, title, count, latest_posted_at, replyable}]}
// Read-only: it opens no app, taps nothing and sends nothing. Message text and reply keys are never returned.

var limit = args.limit === undefined ? 50 : args.limit;
if (typeof limit !== 'number' || limit % 1 !== 0 || limit < 1 || limit > 50) return {status: 'invalid_args'};
if (args.package !== undefined && (typeof args.package !== 'string' || !args.package)) return {status: 'invalid_args'};

var options = {limit: limit};
if (args.package) options.package_filter = args.package;
var held = notifications(options).notifications || [];

var groups = [], index = {};
for (var i = 0; i < held.length; i++) {
  var n = held[i], id = n.package + '\n' + n.title;
  if (index[id] === undefined) {
    index[id] = groups.length;
    groups.push({package: n.package, title: n.title, count: 0, latest_posted_at: 0, replyable: false});
  }
  var group = groups[index[id]];
  group.count++;
  if (n.posted_at > group.latest_posted_at) group.latest_posted_at = n.posted_at;
  if (n.reply_key) group.replyable = true;
}
groups.sort(function (a, b) { return b.latest_posted_at - a.latest_posted_at; });
return {status: 'ok', total: held.length, groups: groups};
