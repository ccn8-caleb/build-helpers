# An image whose container exits at once with code 3, after printing why,
# as an app with missing configuration would. Every target should fail the
# deploy and show this.
FROM public.ecr.aws/nginx/nginx:stable-alpine
ARG RUN_ID=local
CMD ["sh", "-c", "echo starting; echo 'FATAL: bh e2e crash test'; exit 3"]
