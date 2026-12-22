export interface RedisCommandHint {
  cmd: string;
  syntax: string;
  summary: string;
}

const HINTS: RedisCommandHint[] = [
  { cmd: 'PING', syntax: 'PING [message]', summary: 'Check server connectivity' },
  { cmd: 'GET', syntax: 'GET key', summary: 'Get string value of key' },
  { cmd: 'MGET', syntax: 'MGET key [key ...]', summary: 'Get values of multiple keys' },
  { cmd: 'SET', syntax: 'SET key value [EX seconds | PX ms] [NX | XX]', summary: 'Set string value' },
  { cmd: 'DEL', syntax: 'DEL key [key ...]', summary: 'Delete one or more keys' },
  { cmd: 'EXISTS', syntax: 'EXISTS key [key ...]', summary: 'Check if keys exist' },
  { cmd: 'TYPE', syntax: 'TYPE key', summary: 'Return data type stored at key' },
  { cmd: 'TTL', syntax: 'TTL key', summary: 'Remaining time to live in seconds' },
  { cmd: 'EXPIRE', syntax: 'EXPIRE key seconds', summary: 'Set key expiration in seconds' },
  { cmd: 'PERSIST', syntax: 'PERSIST key', summary: 'Remove expiration from key' },
  { cmd: 'INCR', syntax: 'INCR key', summary: 'Increment integer value by 1' },
  { cmd: 'DECR', syntax: 'DECR key', summary: 'Decrement integer value by 1' },
  { cmd: 'SCAN', syntax: 'SCAN cursor [MATCH pattern] [COUNT count]', summary: 'Incrementally iterate keys' },
  { cmd: 'DBSIZE', syntax: 'DBSIZE', summary: 'Count keys in active logical DB' },
  { cmd: 'INFO', syntax: 'INFO [section]', summary: 'Server diagnostics and stats' },
  { cmd: 'HGET', syntax: 'HGET key field', summary: 'Get value of a hash field' },
  { cmd: 'HSET', syntax: 'HSET key field value [field value ...]', summary: 'Set fields in a hash' },
  { cmd: 'HDEL', syntax: 'HDEL key field [field ...]', summary: 'Delete fields from a hash' },
  { cmd: 'HGETALL', syntax: 'HGETALL key', summary: 'Return all fields and values in a hash' },
  { cmd: 'HSCAN', syntax: 'HSCAN key cursor [MATCH pattern] [COUNT count]', summary: 'Iterate hash fields' },
  { cmd: 'LPUSH', syntax: 'LPUSH key element [element ...]', summary: 'Prepend elements to list' },
  { cmd: 'RPUSH', syntax: 'RPUSH key element [element ...]', summary: 'Append elements to list' },
  { cmd: 'LRANGE', syntax: 'LRANGE key start stop', summary: 'Get slice of list elements' },
  { cmd: 'LLEN', syntax: 'LLEN key', summary: 'Get length of list' },
  { cmd: 'SADD', syntax: 'SADD key member [member ...]', summary: 'Add members to a set' },
  { cmd: 'SREM', syntax: 'SREM key member [member ...]', summary: 'Remove members from a set' },
  { cmd: 'SMEMBERS', syntax: 'SMEMBERS key', summary: 'List all members in a set' },
  { cmd: 'ZADD', syntax: 'ZADD key score member [score member ...]', summary: 'Add scored members to sorted set' },
  { cmd: 'ZRANGE', syntax: 'ZRANGE key start stop [WITHSCORES]', summary: 'Return range from sorted set' },
  { cmd: 'ZREM', syntax: 'ZREM key member [member ...]', summary: 'Remove members from sorted set' },
  { cmd: 'XADD', syntax: 'XADD key [MAXLEN ~ n] * field value ...', summary: 'Append entry to stream' },
  { cmd: 'XRANGE', syntax: 'XRANGE key start end [COUNT count]', summary: 'Read stream entries oldest-first' },
  { cmd: 'XREVRANGE', syntax: 'XREVRANGE key end start [COUNT count]', summary: 'Read stream entries newest-first' },
  { cmd: 'XTRIM', syntax: 'XTRIM key MAXLEN [~] threshold', summary: 'Trim stream to max length' },
  { cmd: 'XINFO', syntax: 'XINFO GROUPS key | XINFO STREAM key', summary: 'Inspect stream metadata or groups' },
  { cmd: 'XPENDING', syntax: 'XPENDING key group [start end count]', summary: 'Inspect pending group entries' },
  { cmd: 'XACK', syntax: 'XACK key group id [id ...]', summary: 'Acknowledge pending stream entries' },
  { cmd: 'PUBLISH', syntax: 'PUBLISH channel message', summary: 'Publish message to Pub/Sub channel' },
  { cmd: 'PFADD', syntax: 'PFADD key element [element ...]', summary: 'Add elements to HyperLogLog' },
  { cmd: 'PFCOUNT', syntax: 'PFCOUNT key [key ...]', summary: 'Approximate cardinality of HLL' },
  { cmd: 'GETBIT', syntax: 'GETBIT key offset', summary: 'Read bit at offset' },
  { cmd: 'SETBIT', syntax: 'SETBIT key offset 0|1', summary: 'Set bit at offset' },
  { cmd: 'BITCOUNT', syntax: 'BITCOUNT key [start end [BYTE|BIT]]', summary: 'Count set bits in string' },
  { cmd: 'SLOWLOG', syntax: 'SLOWLOG GET [count]', summary: 'Read recent slow commands' },
  { cmd: 'MEMORY', syntax: 'MEMORY USAGE key', summary: 'Estimate memory bytes used by key' },
];

export function matchRedisHint(input: string): RedisCommandHint | null {
  const firstToken = input.trim().split(/\s+/)[0]?.toUpperCase() ?? '';
  if (!firstToken) return null;
  const exact = HINTS.find((h) => h.cmd === firstToken);
  if (exact) return exact;
  return HINTS.find((h) => h.cmd.startsWith(firstToken)) ?? null;
}
