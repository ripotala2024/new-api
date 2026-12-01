package mirror

import (
 "errors"
 "net/url"
 "regexp"
 "strings"
)

var ossRegionPattern=regexp.MustCompile("^[a-z]{2}-[a-z0-9-]+$")
var ossBucketPattern=regexp.MustCompile("^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$")

// Alibaba's S3-compatible endpoint is not the native OSS endpoint.
// Existing COS, MinIO and other S3 URLs remain unchanged.
func validateOSSBackupEndpoint(c BackupConfig,u *url.URL)error{
 host:=strings.ToLower(u.Hostname())
 if !strings.HasSuffix(host,".aliyuncs.com")||!strings.Contains(host,"oss-"){return nil}
 if !strings.HasPrefix(host,"s3.oss-"){return errors.New("OSS S3 endpoint must be https://s3.oss-<region>-internal.aliyuncs.com (without bucket prefix)")}
 region:=strings.TrimSuffix(strings.TrimPrefix(host,"s3.oss-"),".aliyuncs.com")
 region=strings.TrimSuffix(region,"-internal")
 if !ossRegionPattern.MatchString(region)||c.S3Region!=region{return errors.New("OSS endpoint and S3 signing region must match")}
 if u.Scheme!="https"||u.Port()!=""||(u.Path!=""&&u.Path!="/")||c.S3PathStyle||!ossBucketPattern.MatchString(c.S3Bucket){return errors.New("OSS requires HTTPS virtual-hosted style, DNS bucket name and a base endpoint")}
 return nil
}
