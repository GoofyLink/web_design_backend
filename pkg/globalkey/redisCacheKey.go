package globalkey

// Redis keys outside model cache keys live here; model cache keys live in each model package.

// CacheUserTokenKey formats the Redis key for a logged-in user's token.
const CacheUserTokenKey = "user_token:%d"
