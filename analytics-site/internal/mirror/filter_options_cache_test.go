package mirror

import "testing"

func TestFilterOptionsCacheKeySeparatesCategory(t *testing.T) {
    cache := &ResultCache{prefix: "test:"}
    drawing := cache.filterOptionsKey("source", "drawing", "status", "success")
    task := cache.filterOptionsKey("source", "task", "status", "success")
    if drawing == task {
        t.Fatalf("candidate cache key must include category")
    }
}

func TestFilterOptionCategoryScope(t *testing.T) {
    cases := []struct {
        category string
        field    string
        want     bool
    }{
        {"common", "user_id", true},
        {"common", "token_id", true},
        {"login", "login_method", true},
        {"drawing", "status", true},
        {"task", "action", true},
        {"login", "task_id", false},
        {"common", "request_id", false},
    }
    for _, tc := range cases {
        if got := filterOptionCategory(tc.category, tc.field); got != tc.want {
            t.Errorf("%s/%s: got %v, want %v", tc.category, tc.field, got, tc.want)
        }
    }
}
