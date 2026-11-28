# AtlasEngine on AWS

This stack runs the same binary in separate coordinator and worker ECS Fargate services. Workers reach the coordinator through private Cloud Map DNS. ECS retrieves two Secrets Manager values at container startup, and only coordinator containers receive database credentials. ECR stores commit-tagged images and ECS pins each release by digest. CloudWatch retains application logs for seven days. The local Compose monitoring stack remains available for development.

## Prerequisites

- Select a commercial AWS Region and an existing VPC with both DNS support and DNS hostnames enabled. Supply at least two task subnets across availability zones for a multi-AZ demonstration. Tasks use private IPs and need an existing NAT path or VPC endpoints for ECR API, ECR Docker registry, S3, Secrets Manager, and CloudWatch Logs. The coordinator security group accepts the specified private callers.
- Provision a private PostgreSQL database reachable on port 5432 in the same VPC. The stack adds an ingress rule to the database security group for coordinator tasks. Use a dedicated application database and a role with schema creation rights for AtlasEngine startup migrations.
- Create two Secrets Manager secrets in the stack account and Region using the AWS-managed Secrets Manager key. Each secret value is a plain string. Use a generated token for the API and percent-encode URI credentials in the database URL. The AWS image includes the commercial RDS CA bundle.

```text
postgres://atlas:ENCODED_PASSWORD@RDS_ENDPOINT:5432/atlas?sslmode=verify-full&sslrootcert=/etc/ssl/rds-global-bundle.pem
```

Create these secrets through Secrets Manager or a secure local input flow. Give CloudFormation the secret ARNs. The database URL and API token should stay out of source control and GitHub variables.

## Bootstrap

From an authorized shell using AWS CLI v2, deploy the template with a blank image digest. Replace the example values with the network and secret ARNs. Attach a CloudFormation execution service role scoped to this stack's resource types and account. Ensure the account already has the ECS service-linked role if the execution role cannot create it.

```bash
aws cloudformation deploy \
  --region us-east-1 \
  --stack-name atlasengine-portfolio \
  --template-file infra/aws/atlas.yaml \
  --capabilities CAPABILITY_IAM \
  --role-arn "$CFN_ROLE_ARN" \
  --parameter-overrides \
    VpcId=vpc-EXAMPLE \
    TaskSubnets=subnet-EXAMPLE1,subnet-EXAMPLE2 \
    DatabaseSecurityGroup=sg-EXAMPLE1 \
    OperatorSecurityGroup=sg-EXAMPLE2 \
    PrivateDnsNamespace=atlas-portfolio.internal \
    DatabaseUrlSecretArn="$DATABASE_URL_SECRET_ARN" \
    ApiTokenSecretArn="$API_TOKEN_SECRET_ARN"
```

Bootstrap creates the repository, cluster, task execution role, and log group. An operator security group is optional. If supplied, attach it to the VPC host used for API checks. The deployment creates the worker and coordinator services when it receives the first ECR image digest.

## GitHub deployment

Create the GitHub Actions environment `aws-portfolio` and restrict it to the default branch. Configure required reviewers if supported by the repository plan. Add these environment variables:

| Variable | Value |
| --- | --- |
| `AWS_REGION` | Bootstrap Region |
| `AWS_STACK_NAME` | Bootstrap stack name |
| `AWS_DEPLOY_ROLE_ARN` | GitHub OIDC deployment role ARN |
| `AWS_CLOUDFORMATION_ROLE_ARN` | Bootstrap CloudFormation execution role ARN |

Set the OIDC deployment role's trust policy to accept `sts:AssumeRoleWithWebIdentity` from the account's `token.actions.githubusercontent.com` identity provider. Require audience `sts.amazonaws.com` and the exact subject for this repository's `aws-portfolio` environment. Recover the expected subject from your GitHub repository's [OIDC reference](https://docs.github.com/en/actions/reference/security/oidc) because immutable claims can include owner and repository IDs. Grant the following permissions to the role.

- `ecr:GetAuthorizationToken` on `*`, and `ecr:{BatchGetImage,BatchCheckLayerAvailability,CompleteLayerUpload,InitiateLayerUpload,PutImage,UploadLayerPart}` on the stack's ECR repository ARN.
- `cloudformation:{DescribeStacks,CreateChangeSet,DescribeChangeSet,ExecuteChangeSet,DeleteChangeSet}` for the stack and its change sets, according to each action's supported resource types.
- `iam:PassRole` on the designated CloudFormation execution role. Set `iam:PassedToService` to `cloudformation.amazonaws.com`.

The CloudFormation execution role is distinct from the ECS task execution role created by the template. The CloudFormation role needs provisioning access for the stack resources and permission to pass the ECS task execution role to `ecs-tasks.amazonaws.com`. The GitHub role handles deployment and ECS retrieves the application secret values.

Manually run **Deploy AtlasEngine to AWS** on the default branch. It reruns CI, validates CloudFormation, builds the AWS image, pushes a commit tag if needed, and updates the existing stack with the resolved digest. To revert a release, deploy a previously tagged and retained digest using the same stack command with only `ImageDigest=sha256:...` overridden. Review migration compatibility before rolling back application code.

## Verify and stop

Use a client in the selected VPC with the operator security group attached. Read the stack's `CoordinatorUrl` output, check `/readyz`, then submit a job with a unique key and the configured bearer token. Poll `/jobs/{id}` until it completes. The coordinator uses private HTTP behind security-group boundaries. If a shared or public network becomes necessary, put TLS and environment-specific authentication in front of the service.

Watch task health and deployments in ECS and inspect the stack log group in CloudWatch for coordinator startup errors or worker claim failures. Secret updates are injected when ECS starts new tasks. Restart the affected services after coordinating secret rotation.

The first release defaults to one coordinator and two workers at 0.25 vCPU and 512 MiB per Fargate task. ECS, PostgreSQL, private connectivity, Cloud Map, ECR storage, Secrets Manager, and CloudWatch can incur charges. Reuse existing database and networking resources when appropriate. To stop app compute while keeping the bootstrap stack, redeploy it with an empty `ImageDigest`. This deletes the two services and their service-discovery resources. The externally managed network, database and secrets have their own lifecycle. Stack deletion retains the ECR repository and images, so review retention separately.

### AWS references

- [Configure PostgreSQL TLS on RDS](https://docs.aws.amazon.com/AmazonRDS/latest/UserGuide/PostgreSQL.Concepts.General.SSL.html)
- [ECS service discovery](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/service-discovery.html)
- [ECS VPC endpoints](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/vpc-endpoints.html)
- [GitHub Actions OIDC for AWS](https://docs.github.com/en/actions/how-tos/secure-your-work/security-harden-deployments/oidc-in-aws)
