package mirror

import "testing"

func TestOSSBackupEndpointContract(t *testing.T){
 c:=BackupConfig{Target:"s3",S3Endpoint:"https://s3.oss-cn-hangzhou-internal.aliyuncs.com",S3Bucket:"fixture-bucket",S3Prefix:"analytics",S3Region:"cn-hangzhou",S3AccessKey:"fixture",S3SecretKey:"secret"}
 u,e:=backupS3URL(c,"objects-v1/sha256/sample");if e!=nil||u.Host!="fixture-bucket.s3.oss-cn-hangzhou-internal.aliyuncs.com"{t.Fatalf("OSS endpoint %v %v",u,e)}
 c.S3PathStyle=true;if e=c.Validate();e==nil{t.Fatal("OSS path style accepted")}
 c.S3PathStyle=false;c.S3Region="cn-shanghai";if e=c.Validate();e==nil{t.Fatal("wrong signing region accepted")}
 c.S3Region="cn-hangzhou";c.S3Endpoint="https://oss-cn-hangzhou-internal.aliyuncs.com";if e=c.Validate();e==nil{t.Fatal("native OSS endpoint accepted")}
 c.S3Endpoint="https://cos.ap-guangzhou.myqcloud.com";c.S3Region="ap-guangzhou"
 if e=c.Validate();e!=nil{t.Fatal("COS affected",e)}
}
